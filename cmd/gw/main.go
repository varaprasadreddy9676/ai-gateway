package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: gw serve|worker|migrate")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("GW_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://gw:gw@localhost:5432/gw?sslmode=disable"
	}
	s, e := store.Open(ctx, dsn)
	if e != nil {
		log.Fatal(e)
	}
	defer s.Close()
	switch os.Args[1] {
	case "migrate":
		if e = s.Migrate(ctx); e != nil {
			log.Fatal(e)
		}
		if e = tasks.MigrateRiver(ctx, s.DB); e != nil {
			log.Fatal(e)
		}
	case "serve":
		if e = s.Migrate(ctx); e != nil {
			log.Fatal(e)
		}
		if e = tasks.MigrateRiver(ctx, s.DB); e != nil {
			log.Fatal(e)
		}
		producer, err := tasks.NewProducer(s.DB)
		if err != nil {
			log.Fatal(err)
		}
		defer producer.Stop(ctx)
		path := os.Getenv("GW_ADMIN_TOKEN_FILE")
		if path == "" {
			log.Fatal("GW_ADMIN_TOKEN_FILE is required")
		}
		loginService, err := logins.New(s)
		if err != nil {
			log.Fatal(err)
		}
		started := time.Now()
		if err = heartbeat(ctx, s, "gateway", env("GW_VERSION", "dev"), started); err != nil {
			log.Fatal(err)
		}
		var models modelgw.Backend
		if bifrostURL := os.Getenv("GW_BIFROST_URL"); bifrostURL != "" {
			models, err = modelgw.NewBifrost(bifrostURL, os.Getenv("GW_BIFROST_TOKEN"))
			if err != nil {
				log.Fatal(err)
			}
		}
		go heartbeatLoop(ctx, s, "gateway", env("GW_VERSION", "dev"), started, 15*time.Second)
		srv := &http.Server{Addr: env("GW_LISTEN", ":8080"), Handler: (&api.Server{Store: s, AdminToken: path, River: producer, Tasks: &api.DBSubmitter{DB: s.DB, River: producer}, Logins: loginService, ModelGW: models, Sessions: sessions.New(s.DB, nil)}).Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		listener, listenErr := net.Listen("tcp", srv.Addr)
		if listenErr != nil {
			log.Fatal(listenErr)
		}
		log.Printf("gw serving on %s", listener.Addr())
		if e = serveHTTP(ctx, srv, listener, shutdownTimeout()); e != nil {
			log.Fatal(e)
		}
		log.Print("gw stopped")
	case "worker":
		runnerClient, err := runner.NewFromEnv()
		if err != nil {
			log.Fatal(err)
		}
		defer runnerClient.Docker.Close()
		if runnerClient.Instance, err = tasks.InstanceID(ctx, s.DB); err != nil {
			log.Fatal("gateway instance ID: ", err)
		}
		if err = runnerClient.EnsureAgentNetwork(ctx, agentNetwork()); err != nil {
			log.Fatal("agent network: ", err)
		}
		sessionService := sessions.New(s.DB, runnerClient.Docker)
		if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
			log.Fatal("initial runner cleanup: ", err)
		}
		if _, err = sessionService.Cleanup(ctx); err != nil {
			log.Printf("session cleanup: %v", err)
		}
		worker := tasks.NewWorker(s.DB, runnerClient)
		loginService, err := logins.New(s)
		if err != nil {
			log.Fatal(err)
		}
		loginWorker := logins.NewWorker(loginService, runnerClient.Docker)
		go func() {
			if err := loginWorker.Run(ctx); err != nil {
				log.Printf("login worker stopped: %v", err)
			}
		}()
		client, err := worker.Client()
		if err != nil {
			log.Fatal(err)
		}
		if err = client.Start(ctx); err != nil {
			log.Fatal(err)
		}
		// Stop waits for in-flight jobs, but only as long as the shutdown timeout: the task
		// recovery loop re-queues anything a hard exit leaves behind.
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout())
			defer cancel()
			if err := client.Stop(stopCtx); err != nil {
				log.Printf("worker stop: %v", err)
			}
		}()
		if err = worker.RecoverStuckTasks(ctx); err != nil {
			log.Printf("task recovery at start-up: %v", err)
		}
		if err = worker.CleanupFiles(ctx); err != nil {
			log.Printf("file cleanup at start-up: %v", err)
		}
		ticker := time.NewTicker(tasks.RecoveryInterval)
		defer ticker.Stop()
		sessionTicker := time.NewTicker(5 * time.Second)
		defer sessionTicker.Stop()
		fileTicker := time.NewTicker(5 * time.Minute)
		defer fileTicker.Stop()
		log.Print("gw worker started on queue tasks")
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err = worker.RecoverStuckTasks(ctx); err != nil {
					log.Printf("task recovery: %v", err)
				}
				if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
					log.Printf("runner cleanup: %v", err)
				}
			case <-sessionTicker.C:
				if _, err = sessionService.Cleanup(ctx); err != nil {
					log.Printf("session cleanup: %v", err)
				}
			case <-fileTicker.C:
				if err = worker.CleanupFiles(ctx); err != nil {
					log.Printf("file cleanup: %v", err)
				}
			}
		}
	default:
		log.Fatal("unknown subcommand")
	}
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
				log.Printf("%s heartbeat: %v", name, err)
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
