package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const obsQueryTimeout = 5 * time.Second

func parseObsWindow(raw string) (string, time.Duration, int, bool) {
	switch strings.TrimSpace(raw) {
	case "", "1h":
		return "1h", time.Hour, 60, true
	case "15m":
		return "15m", 15 * time.Minute, 60, true
	case "6h":
		return "6h", 6 * time.Hour, 300, true
	case "24h":
		return "24h", 24 * time.Hour, 900, true
	case "7d":
		return "7d", 7 * 24 * time.Hour, 3600, true
	default:
		return "", 0, 0, false
	}
}

func (s *Server) obsSummary(w http.ResponseWriter, r *http.Request) {
	winLabel, dur, _, ok := parseObsWindow(r.URL.Query().Get("window"))
	if !ok {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "window must be 15m, 1h, 6h, 24h, or 7d", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), obsQueryTimeout)
	defer cancel()

	now := time.Now().UTC()
	since := now.Add(-dur)

	var reqTotal, reqErrors int64
	var reqP50, reqP95 float64
	if err := s.Store.DB.QueryRow(ctx,
		`SELECT count(*),
		        count(*) FILTER (WHERE status <> 'succeeded'),
		        COALESCE(percentile_cont(0.50) WITHIN GROUP (ORDER BY duration_ms), 0),
		        COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms), 0)
		 FROM requests WHERE started_at >= $1`, since).
		Scan(&reqTotal, &reqErrors, &reqP50, &reqP95); err != nil {
		fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
		return
	}
	errRate := 0.0
	if reqTotal > 0 {
		errRate = float64(reqErrors) / float64(reqTotal)
	}

	var queued, running, succeeded, failed, cancelled int64
	if err := s.Store.DB.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE status='queued'),
		        count(*) FILTER (WHERE status='running'),
		        count(*) FILTER (WHERE status='succeeded' AND finished_at >= $1),
		        count(*) FILTER (WHERE status IN ('failed','timed_out') AND finished_at >= $1),
		        count(*) FILTER (WHERE status IN ('cancelled','canceled') AND finished_at >= $1)
		 FROM tasks`, since).
		Scan(&queued, &running, &succeeded, &failed, &cancelled); err != nil {
		fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
		return
	}

	var oldestSecs int64
	var waitP95 float64
	if err := s.Store.DB.QueryRow(ctx,
		`SELECT COALESCE(GREATEST(0, EXTRACT(EPOCH FROM (now() - min(created_at))))::bigint, 0)
		 FROM tasks WHERE status='queued'`).Scan(&oldestSecs); err != nil {
		fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
		return
	}
	_ = s.Store.DB.QueryRow(ctx,
		`SELECT COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (started_at - created_at)) * 1000), 0)
		 FROM tasks WHERE started_at IS NOT NULL AND created_at >= $1`, since).Scan(&waitP95)

	var workersOnline, workersStale int64
	_ = s.Store.DB.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE detail <> 'offline' AND last_seen >= now() - interval '45 seconds'),
		        count(*) FILTER (WHERE detail <> 'offline' AND last_seen < now() - interval '45 seconds')
		 FROM worker_heartbeats`).Scan(&workersOnline, &workersStale)
	if workersOnline == 0 && workersStale == 0 {
		var legacySeen *time.Time
		if err := s.Store.DB.QueryRow(ctx, `SELECT last_seen FROM services_heartbeat WHERE name='worker'`).Scan(&legacySeen); err == nil && legacySeen != nil {
			if now.Sub(*legacySeen) < 45*time.Second {
				workersOnline = 1
			} else {
				workersStale = 1
			}
		}
	}

	var acctUp, acctDown, acctCooldown int64
	if err := s.Store.DB.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE enabled AND health='up' AND (cooldown_until IS NULL OR cooldown_until <= now())),
		        count(*) FILTER (WHERE NOT enabled OR health='down'),
		        count(*) FILTER (WHERE cooldown_until > now())
		 FROM accounts`).Scan(&acctUp, &acctDown, &acctCooldown); err != nil {
		fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"window":       winLabel,
		"generated_at": now,
		"requests": map[string]any{
			"total":      reqTotal,
			"errors":     reqErrors,
			"error_rate": errRate,
			"p50_ms":     int64(reqP50),
			"p95_ms":     int64(reqP95),
		},
		"tasks": map[string]any{
			"queued":    queued,
			"running":   running,
			"succeeded": succeeded,
			"failed":    failed,
			"cancelled": cancelled,
		},
		"queue": map[string]any{
			"oldest_seconds": oldestSecs,
			"p95_wait_ms":    int64(waitP95),
		},
		"workers": map[string]any{
			"online": workersOnline,
			"stale":  workersStale,
		},
		"accounts": map[string]any{
			"up":       acctUp,
			"down":     acctDown,
			"cooldown": acctCooldown,
		},
	})
}

func (s *Server) obsSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	winLabel, dur, defaultStep, ok := parseObsWindow(q.Get("window"))
	if !ok {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "window must be 15m, 1h, 6h, 24h, or 7d", nil)
		return
	}
	metric := strings.TrimSpace(q.Get("metric"))
	if metric == "" {
		metric = "tasks"
	}
	switch metric {
	case "requests", "errors", "tasks", "latency", "queue_depth", "tokens", "cost":
	default:
		fail(w, r, http.StatusBadRequest, "invalid_filter", "invalid observability metric", nil)
		return
	}
	step := defaultStep
	if raw := strings.TrimSpace(q.Get("step")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 60 || n > 86400 {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "step must be between 60 and 86400 seconds", nil)
			return
		}
		if int(dur.Seconds())%n != 0 && n < int(dur.Seconds()) {
			// Still keep step cleanly aligned or allow divisor steps cleanly.
		}
		step = n
	}

	ctx, cancel := context.WithTimeout(r.Context(), obsQueryTimeout)
	defer cancel()

	now := time.Now().UTC().Truncate(time.Duration(step) * time.Second)
	since := now.Add(-dur)
	points := make([]map[string]any, 0)

	switch metric {
	case "tasks":
		rows, err := s.Store.DB.Query(ctx,
			`WITH buckets AS (
			   SELECT generate_series($1::timestamptz, $2::timestamptz, make_interval(secs => $3)) AS bucket
			 )
			 SELECT b.bucket,
			        count(t.id) FILTER (WHERE t.status='succeeded' AND t.finished_at >= b.bucket AND t.finished_at < b.bucket + make_interval(secs => $3)),
			        count(t.id) FILTER (WHERE t.status IN ('failed','timed_out') AND t.finished_at >= b.bucket AND t.finished_at < b.bucket + make_interval(secs => $3)),
			        count(t.id) FILTER (WHERE t.status IN ('cancelled','canceled') AND t.finished_at >= b.bucket AND t.finished_at < b.bucket + make_interval(secs => $3)),
			        count(t.id) FILTER (WHERE t.status='queued' AND t.created_at <= b.bucket + make_interval(secs => $3))
			 FROM buckets b
			 LEFT JOIN tasks t ON (t.finished_at >= $1 OR t.status='queued')
			 GROUP BY b.bucket
			 ORDER BY b.bucket ASC`, since, now, step)
		if err != nil {
			fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var at time.Time
			var succ, failC, canc, qC int64
			if rows.Scan(&at, &succ, &failC, &canc, &qC) == nil {
				points = append(points, map[string]any{"at": at, "succeeded": succ, "failed": failC, "cancelled": canc, "queued": qC})
			}
		}
	case "requests", "errors", "latency", "tokens", "cost":
		rows, err := s.Store.DB.Query(ctx,
			`WITH buckets AS (
			   SELECT generate_series($1::timestamptz, $2::timestamptz, make_interval(secs => $3)) AS bucket
			 )
			 SELECT b.bucket,
			        count(r.id),
			        count(r.id) FILTER (WHERE r.status <> 'succeeded'),
			        COALESCE(percentile_cont(0.50) WITHIN GROUP (ORDER BY r.duration_ms), 0)::bigint,
			        COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY r.duration_ms), 0)::bigint,
			        COALESCE(sum(r.input_tokens), 0),
			        COALESCE(sum(r.output_tokens), 0),
			        COALESCE(sum(r.cost_usd), 0)
			 FROM buckets b
			 LEFT JOIN requests r ON r.started_at >= b.bucket AND r.started_at < b.bucket + make_interval(secs => $3)
			 GROUP BY b.bucket
			 ORDER BY b.bucket ASC`, since, now, step)
		if err != nil {
			fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var at time.Time
			var tot, errs, p50, p95, inTok, outTok int64
			var cost float64
			if rows.Scan(&at, &tot, &errs, &p50, &p95, &inTok, &outTok, &cost) == nil {
				pt := map[string]any{"at": at}
				switch metric {
				case "requests":
					pt["requests"] = tot
					pt["errors"] = errs
				case "errors":
					pt["errors"] = errs
					pt["requests"] = tot
				case "latency":
					pt["p50_ms"] = p50
					pt["p95_ms"] = p95
				case "tokens":
					pt["input_tokens"] = inTok
					pt["output_tokens"] = outTok
				case "cost":
					pt["cost_usd"] = cost
				}
				points = append(points, pt)
			}
		}
	case "queue_depth":
		rows, err := s.Store.DB.Query(ctx,
			`WITH buckets AS (
			   SELECT generate_series($1::timestamptz, $2::timestamptz, make_interval(secs => $3)) AS bucket
			 )
			 SELECT b.bucket,
			        count(t.id) FILTER (WHERE t.created_at <= b.bucket + make_interval(secs => $3) AND (t.started_at IS NULL OR t.started_at > b.bucket + make_interval(secs => $3)) AND (t.finished_at IS NULL OR t.finished_at > b.bucket + make_interval(secs => $3))),
			        COALESCE(MAX(EXTRACT(EPOCH FROM (b.bucket + make_interval(secs => $3) - t.created_at))) FILTER (WHERE t.created_at <= b.bucket + make_interval(secs => $3) AND (t.started_at IS NULL OR t.started_at > b.bucket + make_interval(secs => $3)) AND (t.finished_at IS NULL OR t.finished_at > b.bucket + make_interval(secs => $3))), 0)::bigint
			 FROM buckets b
			 LEFT JOIN tasks t ON t.created_at <= $2 + make_interval(secs => $3) AND (t.finished_at IS NULL OR t.finished_at >= $1)
			 GROUP BY b.bucket
			 ORDER BY b.bucket ASC`, since, now, step)
		if err != nil {
			fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var at time.Time
			var depth, oldest int64
			if rows.Scan(&at, &depth, &oldest) == nil {
				if oldest < 0 {
					oldest = 0
				}
				points = append(points, map[string]any{"at": at, "depth": depth, "oldest_seconds": oldest})
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"metric": metric,
		"window": winLabel,
		"step":   step,
		"points": points,
	})
}

func (s *Server) obsBreakdown(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	winLabel, dur, _, ok := parseObsWindow(q.Get("window"))
	if !ok {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "window must be 15m, 1h, 6h, 24h, or 7d", nil)
		return
	}
	groupBy := strings.TrimSpace(q.Get("group_by"))
	if groupBy == "" {
		groupBy = "app"
	}
	var keyExpr, labelExpr, joinClause, inflightExpr string
	switch groupBy {
	case "app":
		keyExpr = "COALESCE(r.application_id, 'unassigned')"
		labelExpr = "COALESCE(MAX(a.name), MAX(r.application_id), 'Unassigned')"
		joinClause = "LEFT JOIN applications a ON a.id = r.application_id"
		inflightExpr = "(SELECT count(*) FROM tasks t WHERE COALESCE(t.application_id, 'unassigned') = agg.grp_key AND t.status='running')"
	case "profile":
		keyExpr = "COALESCE(NULLIF(r.profile,''), 'unknown')"
		labelExpr = "COALESCE(NULLIF(r.profile,''), 'unknown')"
		inflightExpr = "(SELECT count(*) FROM tasks t WHERE COALESCE(NULLIF(t.profile,''), 'unknown') = agg.grp_key AND t.status='running')"
	case "engine":
		keyExpr = "COALESCE(NULLIF(r.engine,''), 'unknown')"
		labelExpr = "COALESCE(NULLIF(r.engine,''), 'unknown')"
		inflightExpr = "(SELECT count(*) FROM tasks t WHERE COALESCE(NULLIF(t.engine,''), 'unknown') = agg.grp_key AND t.status='running')"
	case "account":
		keyExpr = "COALESCE(r.account_id, 'unassigned')"
		labelExpr = "COALESCE(MAX(c.name), MAX(r.account_id), 'Unassigned')"
		joinClause = "LEFT JOIN accounts c ON c.id = r.account_id"
		inflightExpr = "(SELECT count(*) FROM tasks t WHERE COALESCE(t.account_id, 'unassigned') = agg.grp_key AND t.status='running')"
	default:
		fail(w, r, http.StatusBadRequest, "invalid_filter", "group_by must be app, profile, engine, or account", nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), obsQueryTimeout)
	defer cancel()
	since := time.Now().UTC().Add(-dur)

	sqlStr := `WITH agg AS (
	             SELECT ` + keyExpr + ` AS grp_key, ` + labelExpr + ` AS grp_label,
	                    count(*) AS tot,
	                    count(*) FILTER (WHERE r.status <> 'succeeded') AS fails,
	                    COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY r.duration_ms), 0)::bigint AS p95,
	                    COALESCE(sum(r.input_tokens), 0) AS in_tok,
	                    COALESCE(sum(r.output_tokens), 0) AS out_tok,
	                    COALESCE(sum(r.cost_usd), 0) AS cost_usd
	             FROM requests r ` + joinClause + `
	             WHERE r.started_at >= $1
	             GROUP BY 1
	             ORDER BY count(*) DESC
	             LIMIT 100
	           )
	           SELECT agg.grp_key, agg.grp_label, agg.tot, agg.fails, agg.p95, agg.in_tok, agg.out_tok, agg.cost_usd, ` + inflightExpr + `
	           FROM agg
	           ORDER BY agg.tot DESC`

	rows, err := s.Store.DB.Query(ctx, sqlStr, since)
	if err != nil {
		fail(w, r, http.StatusServiceUnavailable, "observability_unavailable", "observability query unavailable", nil)
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var key, label string
		var tot, fails, p95, inTok, outTok, inflight int64
		var cost float64
		if rows.Scan(&key, &label, &tot, &fails, &p95, &inTok, &outTok, &cost, &inflight) == nil {
			items = append(items, map[string]any{
				"key":           key,
				"label":         label,
				"tasks":         tot,
				"failures":      fails,
				"p95_ms":        p95,
				"input_tokens":  inTok,
				"output_tokens": outTok,
				"cost_usd":      cost,
				"inflight":      inflight,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window":   winLabel,
		"group_by": groupBy,
		"items":    items,
	})
}
