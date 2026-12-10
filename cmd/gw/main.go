package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: gw serve|worker|migrate")
	}
	ctx := context.Background()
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
	case "serve":
		if e = s.Migrate(ctx); e != nil {
			log.Fatal(e)
		}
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
		srv := &http.Server{Addr: env("GW_LISTEN", ":8080"), Handler: (&api.Server{Store: s, AdminToken: path, Logins: loginService}).Handler(), ReadHeaderTimeout: 5 * time.Second}
		log.Printf("gw serving on %s", srv.Addr)
		if e = srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			log.Fatal(e)
		}
	case "worker":
		fmt.Fprintln(os.Stderr, "worker is not configured")
		os.Exit(1)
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
