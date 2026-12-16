package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo"
)

// doctorReport is deliberately made only of booleans, counts, names and fixed phrases. It never
// carries a configuration value, a URL, a credential or request content, so it is safe to paste
// into an issue.
type doctorReport struct {
	Build      buildinfo.Info  `json:"build"`
	Mode       string          `json:"deployment_mode"`
	Config     map[string]bool `json:"configured"`
	Database   doctorDB        `json:"database"`
	Services   []doctorService `json:"services,omitempty"`
	Operations map[string]bool `json:"operations_ready"`
	Next       []string        `json:"next_actions"`
}
type doctorDB struct {
	Reachable  bool   `json:"reachable"`
	Migrations int64  `json:"migration_version,omitempty"`
	Problem    string `json:"problem,omitempty"`
}
type doctorService struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	AgeSecs int64  `json:"last_seen_seconds_ago"`
	Healthy bool   `json:"healthy"`
}

// runDoctor performs read-only checks. getenv and the pool are injected so tests can run it offline.
func runDoctor(ctx context.Context, getenv func(string) string, pool *pgxpool.Pool, dbErr error) doctorReport {
	set := func(k string) bool { return strings.TrimSpace(getenv(k)) != "" }
	exists := func(p string) bool {
		if p == "" {
			return false
		}
		_, err := os.Stat(p)
		return err == nil
	}
	r := doctorReport{Build: buildinfo.Get(), Config: map[string]bool{
		"database_url":        set("GW_DATABASE_URL"),
		"model_gateway_url":   set("GW_BIFROST_URL"),
		"model_gateway_token": set("GW_BIFROST_TOKEN"),
		"master_key_file":     exists(getenv("GW_MASTER_KEY_FILE")),
		"workspace_root":      set("GW_WORKSPACE_ROOT"),
		"docker_socket":       exists(orDefault(getenv("GW_DOCKER_SOCKET"), "/var/run/docker.sock")),
		"files_dir":           set("GW_FILES_DIR"),
	}, Operations: map[string]bool{}}
	modelReady, agentReady := r.Config["model_gateway_url"], r.Config["docker_socket"]
	switch {
	case modelReady && agentReady:
		r.Mode = "mixed"
	case modelReady:
		r.Mode = "model-only"
	case agentReady:
		r.Mode = "cli-only"
	default:
		r.Mode = "offline (no model gateway, no runner)"
	}
	switch {
	case dbErr != nil || pool == nil:
		r.Database.Problem = "database is not reachable with the configured settings"
	default:
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := pool.Ping(cctx); err != nil {
			r.Database.Problem = "database did not answer a ping"
			break
		}
		r.Database.Reachable = true
		if err := pool.QueryRow(cctx, `SELECT COALESCE(max(version_id),0) FROM goose_db_version WHERE is_applied`).Scan(&r.Database.Migrations); err != nil {
			r.Database.Problem = "migration table is missing: run `gw migrate`"
		}
		rows, err := pool.Query(cctx, `SELECT name,version,EXTRACT(epoch FROM now()-last_seen)::bigint FROM services_heartbeat ORDER BY name`)
		if err == nil {
			for rows.Next() {
				var s doctorService
				if rows.Scan(&s.Name, &s.Version, &s.AgeSecs) == nil {
					s.Healthy = s.AgeSecs < 60
					r.Services = append(r.Services, s)
				}
			}
			rows.Close()
		}
	}
	db := r.Database.Reachable && r.Database.Problem == ""
	r.Operations["chat_and_embeddings"] = db && modelReady
	r.Operations["agent_tasks"] = db && agentReady && r.Config["master_key_file"]
	r.Operations["files"] = db && r.Config["files_dir"]
	r.Operations["direct_media"] = db // media goes straight to an account's own provider URL
	if !r.Config["database_url"] {
		r.Next = append(r.Next, "Set GW_DATABASE_URL (a PostgreSQL connection string).")
	}
	if !db {
		r.Next = append(r.Next, "Start PostgreSQL and run `gw migrate`.")
	}
	if !modelReady && !agentReady {
		r.Next = append(r.Next, "Offline: nothing can run yet. For a zero-credential trial use the mock provider in docs/GETTING-STARTED.md, or set GW_BIFROST_URL for model access, or mount the Docker socket on a worker for CLI agents.")
	}
	if agentReady && !r.Config["master_key_file"] {
		r.Next = append(r.Next, "Create the master key file (GW_MASTER_KEY_FILE); API credentials cannot be stored without it.")
	}
	if len(r.Services) == 0 && db {
		r.Next = append(r.Next, "No service has reported a heartbeat: start `gw serve` and `gw worker`.")
	}
	for _, s := range r.Services {
		if !s.Healthy {
			r.Next = append(r.Next, "Service "+s.Name+" has not reported recently; check its logs.")
		}
	}
	if len(r.Next) == 0 {
		r.Next = []string{"Nothing to fix. Try a request from docs/GETTING-STARTED.md."}
	}
	return r
}

func printDoctor(w io.Writer, r doctorReport, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r)
		return
	}
	fmt.Fprintf(w, "gw %s (%s)\nmode: %s\n", r.Build.Version, r.Build.Commit, r.Mode)
	fmt.Fprintf(w, "database: reachable=%v migration=%d %s\n", r.Database.Reachable, r.Database.Migrations, r.Database.Problem)
	for k, v := range r.Config {
		fmt.Fprintf(w, "  configured %-20s %v\n", k, v)
	}
	for k, v := range r.Operations {
		fmt.Fprintf(w, "  ready %-22s %v\n", k, v)
	}
	for _, s := range r.Services {
		fmt.Fprintf(w, "  service %s %s healthy=%v\n", s.Name, s.Version, s.Healthy)
	}
	for _, n := range r.Next {
		fmt.Fprintln(w, "next:", n)
	}
}

// versionString is what services report in their heartbeat: GW_VERSION if an operator set it,
// otherwise the build's own version and commit.
func versionString() string {
	if v := os.Getenv("GW_VERSION"); v != "" {
		return v
	}
	b := buildinfo.Get()
	c := b.Commit
	if len(c) > 12 {
		c = c[:12]
	}
	return b.Version + "+" + c
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
