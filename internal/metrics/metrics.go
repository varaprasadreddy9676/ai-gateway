package metrics

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	maxAppLabels   = 500
	scrapeTimeout  = 2 * time.Second
	workerStaleAge = 45.0
)

// Collector owns gateway Prometheus metrics and an optional dedicated HTTP listener.
type Collector struct {
	Namespace string
	Registry  *prometheus.Registry
	db        *pgxpool.Pool

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	tasksTotal   *prometheus.CounterVec
	taskDuration *prometheus.HistogramVec
	providerErrs *prometheus.CounterVec
	tokensTotal  *prometheus.CounterVec
	costUSDTotal *prometheus.CounterVec
	webhookTotal *prometheus.CounterVec
	queueWait    prometheus.Histogram
	startupDur   *prometheus.HistogramVec
	warmEvents   *prometheus.CounterVec
	warmIdleSecs prometheus.Counter
	warmIdle     prometheus.Gauge
	warmReserved prometheus.Gauge

	mu      sync.Mutex
	seenApp map[string]struct{}
	warned  bool
}

// New creates a Prometheus metrics registry and optional SQL-backed gauge collector.
func New(db *pgxpool.Pool) *Collector {
	ns := strings.TrimSpace(os.Getenv("GW_METRICS_NAMESPACE"))
	if ns == "" {
		ns = "gw"
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	c := &Collector{
		Namespace: ns,
		Registry:  reg,
		db:        db,
		seenApp:   make(map[string]struct{}),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "http_requests_total", Help: "Total HTTP requests served.",
		}, []string{"route", "method", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "http_request_duration_seconds", Help: "HTTP request latency seconds.",
		}, []string{"route", "method"}),
		tasksTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "tasks_total", Help: "Total terminal tasks.",
		}, []string{"app", "profile", "engine", "status"}),
		taskDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: ns, Name: "task_duration_seconds", Help: "Task wall time seconds.",
		}, []string{"app", "profile", "engine", "status"}),
		providerErrs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "provider_errors_total", Help: "Total provider errors.",
		}, []string{"engine", "error_type"}),
		tokensTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "tokens_total", Help: "Total reported tokens.",
		}, []string{"app", "profile", "engine", "direction"}),
		costUSDTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "cost_usd_total", Help: "Total recorded USD cost.",
		}, []string{"app", "profile", "engine"}),
		webhookTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: ns, Name: "webhook_deliveries_total", Help: "Webhook delivery outcomes.",
		}, []string{"event", "status"}),
		queueWait:    prometheus.NewHistogram(prometheus.HistogramOpts{Namespace: ns, Name: "task_queue_wait_seconds", Help: "Seconds between task creation and the start of execution."}),
		startupDur:   prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: ns, Name: "runner_startup_seconds", Help: "Container create-to-start seconds.", Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 15, 60}}, []string{"cold_reason"}),
		warmEvents:   prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: ns, Name: "warm_events_total", Help: "Warm capacity events: hit, miss, created, create_failed, discarded_*."}, []string{"event"}),
		warmIdleSecs: prometheus.NewCounter(prometheus.CounterOpts{Namespace: ns, Name: "warm_idle_seconds_total", Help: "Seconds warm slots spent idle (the idle cost, in container-seconds)."}),
		warmIdle:     prometheus.NewGauge(prometheus.GaugeOpts{Namespace: ns, Name: "warm_idle_containers", Help: "Idle warm slots now."}),
		warmReserved: prometheus.NewGauge(prometheus.GaugeOpts{Namespace: ns, Name: "warm_idle_reserved_memory_bytes", Help: "Upper bound of memory idle warm slots may use (their memory limits)."}),
	}

	reg.MustRegister(
		c.httpRequests, c.httpDuration, c.tasksTotal, c.taskDuration,
		c.providerErrs, c.tokensTotal, c.costUSDTotal, c.webhookTotal, c.queueWait, c.startupDur, c.warmEvents, c.warmIdleSecs, c.warmIdle, c.warmReserved,
	)
	if db != nil {
		reg.MustRegister(&sqlGaugeCollector{ns: ns, db: db})
	}
	return c
}

// ListenAddress returns GW_METRICS_LISTEN (default 127.0.0.1:9090; explicit empty disables).
func ListenAddress() string {
	v, ok := os.LookupEnv("GW_METRICS_LISTEN")
	if !ok {
		return "127.0.0.1:9090"
	}
	return strings.TrimSpace(v)
}

// MetricsPath returns GW_METRICS_PATH (default /metrics).
func MetricsPath() string {
	v := strings.TrimSpace(os.Getenv("GW_METRICS_PATH"))
	if v == "" {
		return "/metrics"
	}
	if !strings.HasPrefix(v, "/") {
		return "/" + v
	}
	return v
}

// Handler returns the promhttp handler for this collector.
func (c *Collector) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(MetricsPath(), promhttp.HandlerFor(c.Registry, promhttp.HandlerOpts{}))
	return mux
}

// Serve starts the dedicated metrics HTTP server in the background when addr is non-empty.
// It shuts down gracefully when ctx is cancelled.
func (c *Collector) Serve(ctx context.Context, addr string) (net.Listener, error) {
	if c == nil || strings.TrimSpace(addr) == "" {
		return nil, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{
		Handler:           c.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Warn("metrics server stopped", "error", err)
		}
	}()
	slog.Info("metrics server listening", "addr", ln.Addr().String(), "path", MetricsPath())
	return ln, nil
}

func (c *Collector) boundApp(app string) string {
	if c == nil || app == "" {
		return "unknown"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.seenApp[app]; ok {
		return app
	}
	if len(c.seenApp) >= maxAppLabels {
		if !c.warned {
			c.warned = true
			slog.Warn("metrics app label cardinality limit reached; collapsing new apps to other", "limit", maxAppLabels)
		}
		return "other"
	}
	c.seenApp[app] = struct{}{}
	return app
}

func (c *Collector) RecordHTTP(route, method string, status int, dur time.Duration) {
	if c == nil {
		return
	}
	if route == "" {
		route = "unknown"
	}
	c.httpRequests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	c.httpDuration.WithLabelValues(route, method).Observe(dur.Seconds())
}

func (c *Collector) RecordTask(app, profile, engine, status string, dur time.Duration) {
	if c == nil {
		return
	}
	bApp := c.boundApp(app)
	c.tasksTotal.WithLabelValues(bApp, fallback(profile), fallback(engine), fallback(status)).Inc()
	c.taskDuration.WithLabelValues(bApp, fallback(profile), fallback(engine), fallback(status)).Observe(dur.Seconds())
}

func (c *Collector) RecordProviderError(engine, errType string) {
	if c == nil {
		return
	}
	c.providerErrs.WithLabelValues(fallback(engine), fallback(errType)).Inc()
}

func (c *Collector) RecordTokens(app, profile, engine string, input, output int64) {
	if c == nil {
		return
	}
	bApp := c.boundApp(app)
	if input > 0 {
		c.tokensTotal.WithLabelValues(bApp, fallback(profile), fallback(engine), "input").Add(float64(input))
	}
	if output > 0 {
		c.tokensTotal.WithLabelValues(bApp, fallback(profile), fallback(engine), "output").Add(float64(output))
	}
}

func (c *Collector) RecordCost(app, profile, engine string, costUSD float64) {
	if c == nil || costUSD <= 0 {
		return
	}
	c.costUSDTotal.WithLabelValues(c.boundApp(app), fallback(profile), fallback(engine)).Add(costUSD)
}

func (c *Collector) RecordWebhook(event, status string) {
	if c == nil {
		return
	}
	c.webhookTotal.WithLabelValues(fallback(event), fallback(status)).Inc()
}

func fallback(v string) string {
	if strings.TrimSpace(v) == "" {
		return "unknown"
	}
	return v
}

type sqlGaugeCollector struct {
	ns string
	db *pgxpool.Pool
}

func (g *sqlGaugeCollector) desc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(prometheus.BuildFQName(g.ns, "", name), help, labels, nil)
}

func (g *sqlGaugeCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- g.desc("task_queue_depth", "Queued tasks count.", "queue")
	ch <- g.desc("tasks_inflight", "Running tasks count.", "app", "profile")
	ch <- g.desc("queue_oldest_seconds", "Age of oldest queued task.", "queue")
	ch <- g.desc("account_health", "Account health state (1=up, 0=otherwise).", "engine", "account")
	ch <- g.desc("account_concurrency_inuse", "Running tasks per account.", "engine", "account")
	ch <- g.desc("account_cooldown_seconds", "Remaining account cooldown seconds.", "engine", "account")
	ch <- g.desc("budget_utilization_ratio", "Monthly spend / budget ratio.", "app")
	ch <- g.desc("worker_heartbeat_age_seconds", "Age of worker last heartbeat.", "worker", "role")
	ch <- g.desc("worker_leader", "1 for the active maintenance leader.", "role")
	ch <- g.desc("scrape_error", "1 if gauge SQL scrape failed.")
}

func (g *sqlGaugeCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()

	scrapeErr := 0.0
	defer func() {
		ch <- prometheus.MustNewConstMetric(g.desc("scrape_error", "1 if gauge SQL scrape failed."), prometheus.GaugeValue, scrapeErr)
	}()

	var queueDepth int64
	var oldestSecs float64
	if err := g.db.QueryRow(ctx, `SELECT count(*), COALESCE(EXTRACT(EPOCH FROM (now() - min(created_at))), 0) FROM tasks WHERE status='queued'`).Scan(&queueDepth, &oldestSecs); err != nil {
		scrapeErr = 1
		return
	}
	if oldestSecs < 0 {
		oldestSecs = 0
	}
	ch <- prometheus.MustNewConstMetric(g.desc("task_queue_depth", "Queued tasks count.", "queue"), prometheus.GaugeValue, float64(queueDepth), "tasks")
	ch <- prometheus.MustNewConstMetric(g.desc("queue_oldest_seconds", "Age of oldest queued task.", "queue"), prometheus.GaugeValue, oldestSecs, "tasks")

	inflightRows, err := g.db.Query(ctx, `SELECT COALESCE(application_id,'unknown'), profile, count(*) FROM tasks WHERE status='running' GROUP BY 1, 2 LIMIT 500`)
	if err != nil {
		scrapeErr = 1
		return
	}
	for inflightRows.Next() {
		var appID, profile string
		var cnt int64
		if inflightRows.Scan(&appID, &profile, &cnt) == nil {
			ch <- prometheus.MustNewConstMetric(g.desc("tasks_inflight", "Running tasks count.", "app", "profile"), prometheus.GaugeValue, float64(cnt), appID, profile)
		}
	}
	inflightRows.Close()

	acctRows, err := g.db.Query(ctx,
		`SELECT a.id, a.engine, a.health, a.enabled,
		        GREATEST(0, COALESCE(EXTRACT(EPOCH FROM (a.cooldown_until - now())), 0)),
		        (SELECT count(*) FROM tasks t WHERE t.account_id=a.id AND t.status='running')
		 FROM accounts a`)
	if err != nil {
		scrapeErr = 1
		return
	}
	for acctRows.Next() {
		var id, eng, health string
		var enabled bool
		var cooldown float64
		var busy int64
		if acctRows.Scan(&id, &eng, &health, &enabled, &cooldown, &busy) == nil {
			up := 0.0
			if enabled && health == "up" {
				up = 1.0
			}
			ch <- prometheus.MustNewConstMetric(g.desc("account_health", "Account health state (1=up, 0=otherwise).", "engine", "account"), prometheus.GaugeValue, up, eng, id)
			ch <- prometheus.MustNewConstMetric(g.desc("account_concurrency_inuse", "Running tasks per account.", "engine", "account"), prometheus.GaugeValue, float64(busy), eng, id)
			ch <- prometheus.MustNewConstMetric(g.desc("account_cooldown_seconds", "Remaining account cooldown seconds.", "engine", "account"), prometheus.GaugeValue, cooldown, eng, id)
		}
	}
	acctRows.Close()

	budgetRows, err := g.db.Query(ctx,
		`SELECT a.id, a.budget_usd,
		        COALESCE((SELECT sum(r.cost_usd) FROM requests r WHERE r.application_id=a.id AND r.started_at >= date_trunc('month', now())), 0)
		 FROM applications a LIMIT 500`)
	if err != nil {
		scrapeErr = 1
		return
	}
	for budgetRows.Next() {
		var appID string
		var budget, spend float64
		if budgetRows.Scan(&appID, &budget, &spend) == nil {
			ratio := 0.0
			if budget > 0 {
				ratio = spend / budget
			}
			ch <- prometheus.MustNewConstMetric(g.desc("budget_utilization_ratio", "Monthly spend / budget ratio.", "app"), prometheus.GaugeValue, ratio, appID)
		}
	}
	budgetRows.Close()

	workerRows, err := g.db.Query(ctx,
		`SELECT worker_id, role, leader, GREATEST(0, EXTRACT(EPOCH FROM (now() - last_seen))), detail
		 FROM worker_heartbeats`)
	if err == nil {
		hasLeader := false
		for workerRows.Next() {
			var wid, role, detail string
			var leader bool
			var age float64
			if workerRows.Scan(&wid, &role, &leader, &age, &detail) == nil {
				ch <- prometheus.MustNewConstMetric(g.desc("worker_heartbeat_age_seconds", "Age of worker last heartbeat.", "worker", "role"), prometheus.GaugeValue, age, wid, role)
				if leader && detail != "offline" && age < workerStaleAge {
					hasLeader = true
					ch <- prometheus.MustNewConstMetric(g.desc("worker_leader", "1 for the active maintenance leader.", "role"), prometheus.GaugeValue, 1, role)
				}
			}
		}
		workerRows.Close()
		if !hasLeader {
			ch <- prometheus.MustNewConstMetric(g.desc("worker_leader", "1 for the active maintenance leader.", "role"), prometheus.GaugeValue, 0, "maintenance")
		}
	}
}

// ObserveQueueWait and ObserveStartup record scheduling latency. cold_reason is "none" for a start that
// needed no image pull, otherwise a fixed reason string (never a user-supplied value).
func (c *Collector) ObserveQueueWait(d time.Duration) {
	if c != nil {
		c.queueWait.Observe(d.Seconds())
	}
}
func (c *Collector) ObserveStartup(d time.Duration, coldReason string) {
	if c == nil {
		return
	}
	if coldReason == "" {
		coldReason = "none"
	}
	c.startupDur.WithLabelValues(coldReason).Observe(d.Seconds())
}

// ObserveWarmEvent and ObserveWarmIdle record warm-capacity behaviour; event names are fixed strings.
func (c *Collector) ObserveWarmEvent(event string) {
	if c != nil {
		c.warmEvents.WithLabelValues(event).Inc()
	}
}
func (c *Collector) ObserveWarmIdle(idle int, reservedBytes int64, idleSeconds float64) {
	if c == nil {
		return
	}
	c.warmIdle.Set(float64(idle))
	c.warmReserved.Set(float64(reservedBytes))
	if idleSeconds > 0 {
		c.warmIdleSecs.Add(idleSeconds)
	}
}
