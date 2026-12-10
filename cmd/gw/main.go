package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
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
		defer loginService.Docker.Close()
		if err = loginService.Recover(ctx); err != nil {
			log.Fatal(err)
		}
		srv := &http.Server{Addr: env("GW_LISTEN", ":8080"), Handler: (&api.Server{Store: s, AdminToken: path, River: producer, Tasks: &api.DBSubmitter{DB: s.DB, River: producer}, Logins: loginService, Sessions: sessions.New(s.DB, nil)}).Handler(), ReadHeaderTimeout: 5 * time.Second}
		log.Printf("gw serving on %s", srv.Addr)
		if e = srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			log.Fatal(e)
		}
	case "worker":
		runnerClient, err := runner.NewFromEnv()
		if err != nil {
			log.Fatal(err)
		}
		defer runnerClient.Docker.Close()
		sessionService := sessions.New(s.DB, runnerClient.Docker)
		if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
			log.Fatal("initial runner cleanup: ", err)
		}
		if _, err = sessionService.Cleanup(ctx); err != nil {
			log.Printf("session cleanup: %v", err)
		}
		worker := tasks.NewWorker(s.DB, runnerClient)
		client, err := worker.Client()
		if err != nil {
			log.Fatal(err)
		}
		if err = client.Start(ctx); err != nil {
			log.Fatal(err)
		}
		defer client.Stop(context.Background())
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		sessionTicker := time.NewTicker(5 * time.Second)
		defer sessionTicker.Stop()
		log.Print("gw worker started on queue tasks")
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err = tasks.RemoveOrphans(ctx, s.DB, runnerClient); err != nil {
					log.Printf("runner cleanup: %v", err)
				}
			case <-sessionTicker.C:
				if _, err = sessionService.Cleanup(ctx); err != nil {
					log.Printf("session cleanup: %v", err)
				}
			}
		}
	default:
		log.Fatal("unknown subcommand")
	}
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
