package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type correlationKey struct{}

var correlationPattern = regexp.MustCompile(`^[A-Za-z0-9._:\-]{1,128}$`)

// correlation validates X-Correlation-ID, an opaque parent identifier a client may share across
// independent calls. It is scoped to the authenticated application, is not a request id, trace
// span or idempotency key, and is never used as a metric label.
func correlation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Correlation-ID"))
		if id == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !correlationPattern.MatchString(id) {
			fail(w, r, 400, "invalid_correlation_id", "X-Correlation-ID must be 1-128 characters of letters, digits, '.', '_', ':' or '-'", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), correlationKey{}, id)))
	})
}

func correlationID(r *http.Request) any {
	if v, _ := r.Context().Value(correlationKey{}).(string); v != "" {
		return v
	}
	return nil
}

// getCorrelation aggregates everything one application did under a correlation id: one workflow,
// its logical requests, every attempt, usage, known cost, and the wall-clock span (overlapping work
// is not double counted, while billable attempt time is summed separately).
func (s *Server) getCorrelation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !correlationPattern.MatchString(id) {
		fail(w, r, 400, "invalid_correlation_id", "invalid correlation id", nil)
		return
	}
	var requests, attempts, failed, unknownCost int64
	var in, out, costMicros, attemptMS *int64
	var first, last *time.Time
	err := s.Store.DB.QueryRow(r.Context(), `WITH rows AS (
		SELECT * FROM requests WHERE application_id=$1 AND (correlation_id=$2 OR task_id IN (SELECT id FROM tasks WHERE application_id=$1 AND correlation_id=$2))
	) SELECT count(DISTINCT COALESCE(logical_request_id, task_id, id::text)), count(*), count(*) FILTER (WHERE status<>'succeeded'),
		count(*) FILTER (WHERE cost_micros IS NULL), sum(input_tokens)::bigint, sum(output_tokens)::bigint, sum(cost_micros)::bigint, sum(duration_ms)::bigint,
		min(started_at), max(started_at + make_interval(secs => duration_ms/1000.0)) FROM rows`, appID(r), id).
		Scan(&requests, &attempts, &failed, &unknownCost, &in, &out, &costMicros, &attemptMS, &first, &last)
	if err != nil {
		internalError(w, r)
		return
	}
	if attempts == 0 {
		fail(w, r, 404, "not_found", "no activity is recorded for this correlation id", nil)
		return
	}
	body := map[string]any{
		"correlation_id": id, "workflows": 1, "requests": requests, "attempts": attempts, "failed_attempts": failed,
		"input_tokens": zeroIfNil(in), "output_tokens": zeroIfNil(out),
		"cost_micros_known": zeroIfNil(costMicros), "attempts_with_unknown_cost": unknownCost,
		"billable_attempt_ms": zeroIfNil(attemptMS), "first_started_at": first,
	}
	if first != nil && last != nil {
		body["wall_ms"] = last.Sub(*first).Milliseconds()
	}
	writeJSON(w, http.StatusOK, body)
}

func zeroIfNil(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
