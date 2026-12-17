package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/varaprasadreddy9676/ai-gateway/internal/perf"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
	"github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logstream"
	"github.com/varaprasadreddy9676/ai-gateway/internal/metrics"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
	"github.com/varaprasadreddy9676/ai-gateway/internal/telemetry"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

func main() {
	setupLogging(os.Stderr)
	if len(os.Args) < 2 {
		fatal("usage: gw serve|worker|migrate")
	}
	if os.Args[1] == "version" {
		b, _ := json.Marshal(buildinfo.Get())
		fmt.Println(string(b))
		return
	}
	if os.Args[1] == "doctor" {
		dsn := os.Getenv("GW_DATABASE_URL")
		var pool *pgxpool.Pool
		var derr error = errors.New("no database url")
		if dsn != "" {
			cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			pool, derr = pgxpool.New(cctx, dsn)
			cancel()
		}
		printDoctor(os.Stdout, runDoctor(context.Background(), os.Getenv, pool, derr), len(os.Args) > 2 && os.Args[2] == "--json")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownTelemetry := telemetry.Init(ctx)
	defer func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = shutdownTelemetry(shCtx)
	}()
	dsn := os.Getenv("GW_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://gw:gw@localhost:5432/gw?sslmode=disable"
	}
	s, e := store.Open(ctx, dsn)
	if e != nil {
		fatal(e)
	}
	defer s.Close()
	switch os.Args[1] {
	case "migrate":
		if e = s.Migrate(ctx); e != nil {
			fatal(e)
		}
		if e = tasks.MigrateRiver(ctx, s.DB); e != nil {
			fatal(e)
		}
	case "serve":
		if e = s.Migrate(ctx); e != nil {
			fatal(e)
		}
		if e = tasks.MigrateRiver(ctx, s.DB); e != nil {
			fatal(e)
		}
		logstream.Attach(ctx, s.DB, "gateway")
		producer, err := tasks.NewProducer(s.DB)
		if err != nil {
			fatal(err)
		}
		defer producer.Stop(ctx)
		path := os.Getenv("GW_ADMIN_TOKEN_FILE")
		if path == "" {
			fatal("GW_ADMIN_TOKEN_FILE is required")
		}
		loginService, err := logins.New(s)
		if err != nil {
			fatal(err)
		}
		started := time.Now()
		if err = heartbeat(ctx, s, "gateway", versionString(), started); err != nil {
			fatal(err)
		}
		var models modelgw.Backend
		if bifrostURL := os.Getenv("GW_BIFROST_URL"); bifrostURL != "" {
			models, err = modelgw.NewBifrost(bifrostURL, os.Getenv("GW_BIFROST_TOKEN"))
			if err != nil {
				fatal(err)
			}
		}
		go heartbeatLoop(ctx, s, "gateway", versionString(), started, 15*time.Second)
		collector := metrics.New(s.DB)
		if metricsAddr := metrics.ListenAddress(); metricsAddr != "" {
			if _, err := collector.Serve(ctx, metricsAddr); err != nil {
				fatal("metrics listener: ", err)
			}
		}
		apiServer := &api.Server{Store: s, AdminToken: path, River: producer, Tasks: &api.DBSubmitter{DB: s.DB, River: producer}, Logins: loginService, ModelGW: models, Sessions: sessions.New(s.DB, nil), Metrics: collector}
		go apiServer.RunBatches(ctx)
		go func() {
			t := time.NewTicker(5 * time.Minute)
			defer t.Stop()
			for {
				apiServer.CleanupWorkspaces(ctx)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
		srv := &http.Server{Addr: env("GW_LISTEN", ":8080"), Handler: apiServer.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		listener, listenErr := net.Listen("tcp", srv.Addr)
		if listenErr != nil {
			fatal(listenErr)
		}
		slog.Info("gw serving", "addr", listener.Addr().String())
		if e = serveHTTP(ctx, srv, listener, shutdownTimeout()); e != nil {
			fatal(e)
		}
		slog.Info("gw stopped")
	case "worker":
		logstream.Attach(ctx, s.DB, "worker")
		workerID := tasks.WorkerID()
		workerRole := tasks.WorkerRole()
		leaderEnabled := tasks.MaintenanceLeaderEnabled(workerRole)
		elector := tasks.NewLeaderElector(s.DB, leaderEnabled)
		defer elector.Release(context.Background())

		runnerClient, err := runner.NewFromEnv()
		if err != nil {
			fatal(err)
		}
		defer runnerClient.Docker.Close()
		if runnerClient.Instance, err = tasks.InstanceID(ctx, s.DB); err != nil {
			fatal("gateway instance ID: ", err)
		}
		if err = runnerClient.EnsureAgentNetwork(ctx, agentNetwork()); err != nil {
			fatal("agent network: ", err)
		}
		if perf.Enabled() {
			go func() {
				pullCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
				defer cancel()
				for ref, perr := range runnerClient.PrePull(pullCtx, runnerClient.Image, strings.TrimSpace(os.Getenv("GW_ANALYSIS_IMAGE"))) {
					slog.Warn("image pre-pull failed; tasks will try to pull on demand", "image", ref, "error", perr)
				}
			}()
		}
		if addr := strings.TrimSpace(os.Getenv("GW_WORKER_METRICS_LISTEN")); addr != "" {
			workerMetrics := metrics.New(s.DB)
			perf.QueueWaitObserver = workerMetrics.ObserveQueueWait
			perf.StartupObserver = func(st perf.Startup) { workerMetrics.ObserveStartup(st.Duration, st.ColdReason) }
			perf.WarmEventObserver = workerMetrics.ObserveWarmEvent
			perf.WarmIdleObserver = workerMetrics.ObserveWarmIdle
			perf.WarmEventObserver = workerMetrics.ObserveWarmEvent
			perf.WarmIdleObserver = workerMetrics.ObserveWarmIdle
			if _, err := workerMetrics.Serve(ctx, addr); err != nil {
				slog.Warn("worker metrics listener failed", "error", err)
			}
		}
		sessionService := sessions.New(s.DB, runnerClient.Docker)
		worker := tasks.NewWorker(s.DB, runnerClient)
		loginService, err := logins.New(s)
		if err != nil {
			fatal(err)
		}
		loginWorker := logins.NewWorker(loginService, runnerClient.Docker)
		loginWorker.WorkerID = workerID
		loginWorker.Role = workerRole
		loginWorker.Instance = runnerClient.Instance
		loginWorker.IsLeader = elector.IsLeader
		loginWorker.RunningTasksCount = worker.ActiveCount

		elector.TryAcquire(ctx)
		if elector.IsLeader() {
			if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
				fatal("initial runner cleanup: ", err)
			}
			if _, err = sessionService.Cleanup(ctx); err != nil {
				slog.Warn("session cleanup", "error", err)
			}
		}

		go func() {
			if err := loginWorker.Run(ctx); err != nil {
				slog.Warn("login worker stopped", "error", err)
			}
		}()

		if workerRole != "maintenance" {
			client, err := worker.Client()
			if err != nil {
				fatal(err)
			}
			if err = client.Start(ctx); err != nil {
				fatal(err)
			}
			// Stop waits for in-flight jobs, but only as long as the shutdown timeout: the task
			// recovery loop re-queues anything a hard exit leaves behind.
			defer func() {
				stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout())
				defer cancel()
				if err := client.Stop(stopCtx); err != nil {
					slog.Warn("worker stop", "error", err)
				}
				runnerClient.CloseWarm()
			}()
		}

		if elector.IsLeader() {
			if workerRole != "maintenance" {
				if err = worker.RecoverStuckTasks(ctx); err != nil {
					slog.Warn("task recovery at start-up", "error", err)
				}
			}
			if err = worker.CleanupFiles(ctx); err != nil {
				slog.Warn("file cleanup at start-up", "error", err)
			}
			cleanupHistory(ctx, worker)
		}
		retention := tasks.RetentionFromEnv()
		slog.Info("history retention", "tasks", retention.Tasks.String(), "requests", retention.Requests.String())
		leaderTicker := time.NewTicker(10 * time.Second)
		defer leaderTicker.Stop()
		ticker := time.NewTicker(tasks.RecoveryInterval)
		defer ticker.Stop()
		sessionTicker := time.NewTicker(5 * time.Second)
		defer sessionTicker.Stop()
		fileTicker := time.NewTicker(5 * time.Minute)
		defer fileTicker.Stop()
		historyTicker := time.NewTicker(tasks.HistoryCleanupInterval)
		defer historyTicker.Stop()
		slog.Info("gw worker started", "queue", "tasks", "worker_id", workerID, "role", workerRole, "leader", elector.IsLeader())
		for {
			select {
			case <-ctx.Done():
				return
			case <-leaderTicker.C:
				elector.TryAcquire(ctx)
			case <-ticker.C:
				if !elector.TryAcquire(ctx) {
					continue
				}
				if worker.ClientInitialized() {
					if err = worker.RecoverStuckTasks(ctx); err != nil {
						slog.Warn("task recovery", "error", err)
					}
				}
				if err = loginWorker.RecoverExpired(ctx); err != nil {
					slog.Warn("login recovery", "error", err)
				}
				if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
					slog.Warn("runner cleanup", "error", err)
				}
			case <-sessionTicker.C:
				if !elector.IsLeader() {
					continue
				}
				if _, err = sessionService.Cleanup(ctx); err != nil {
					slog.Warn("session cleanup", "error", err)
				}
			case <-fileTicker.C:
				if !elector.IsLeader() {
					continue
				}
				if err = worker.CleanupFiles(ctx); err != nil {
					slog.Warn("file cleanup", "error", err)
				}
			case <-historyTicker.C:
				if !elector.IsLeader() {
					continue
				}
				cleanupHistory(ctx, worker)
			}
		}
	default:
		fatal("unknown subcommand")
	}
}

// cleanupHistory prunes tasks and usage rows older than GW_TASK_RETENTION and
// GW_REQUEST_RETENTION. A zero duration disables that side.
func cleanupHistory(ctx context.Context, w *tasks.Worker) {
	deletedTasks, deletedRequests, err := w.CleanupHistory(ctx, tasks.RetentionFromEnv(), time.Now())
	if err != nil {
		slog.Warn("history cleanup", "error", err)
		return
	}
	if deletedTasks > 0 || deletedRequests > 0 {
		slog.Info("history cleanup", "tasks", deletedTasks, "requests", deletedRequests)
	}
	if days := audit.RetentionDaysFromEnv(); days > 0 {
		if deletedAudit, err := audit.Cleanup(ctx, w.DB(), days); err != nil {
			slog.Warn("audit cleanup", "error", err)
		} else if deletedAudit > 0 {
			slog.Info("audit cleanup", "deleted", deletedAudit)
		}
	}
	if deletedAuth, err := auth.CleanupExpired(ctx, w.DB()); err != nil {
		slog.Warn("admin auth cleanup", "error", err)
	} else if deletedAuth > 0 {
		slog.Info("admin auth cleanup", "deleted", deletedAuth)
	}
	if deletedWH, err := webhooks.CleanupDeliveries(ctx, w.DB(), webhooks.RetentionDays()); err != nil {
		slog.Warn("webhook deliveries cleanup", "error", err)
	} else if deletedWH > 0 {
		slog.Info("webhook deliveries cleanup", "deleted", deletedWH)
	}
}

// fatal logs at error level and exits. It replaces log.Fatal so fatal errors are not
// reported as info by the standard-library bridge.
func fatal(values ...any) {
	slog.Error(fmt.Sprint(values...))
	os.Exit(1)
}

func heartbeat(ctx context.Context, s *store.Store, name, version string, started time.Time) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO services_heartbeat(name,version,started_at,last_seen,detail) VALUES($1,$2,$3,now(),'online') ON CONFLICT(name) DO UPDATE SET version=EXCLUDED.version,started_at=EXCLUDED.started_at,last_seen=now(),detail='online'`, name, version, started)
	return err
}

func heartbeatLoop(ctx context.Context, s *store.Store, name, version string, started time.Time, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := heartbeat(ctx, s, name, version, started); err != nil {
				slog.Warn("heartbeat failed", "service", name, "error", err)
			}
		}
	}
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// agentNetwork is the network subscription-account tasks use (GW_AGENT_NETWORK, default gw-agents).
func agentNetwork() string {
	if v := os.Getenv("GW_AGENT_NETWORK"); v != "" {
		return v
	}
	return "gw-agents"
}
