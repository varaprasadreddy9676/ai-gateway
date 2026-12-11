package api

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

type serviceStatus struct {
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	Version   string     `json:"version"`
	UptimeS   int64      `json:"uptime_s"`
	LastCheck *time.Time `json:"last_check"`
	Detail    string     `json:"detail"`
	Managed   bool       `json:"managed"`
	Actions   []string   `json:"actions"`
}
type engineStatus struct {
	Engine       string   `json:"engine"`
	Installed    bool     `json:"installed"`
	Version      string   `json:"version"`
	AuthMethods  []string `json:"auth_methods"`
	Capabilities []string `json:"capabilities"`
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	services := make([]serviceStatus, 0, 3)
	for _, name := range []string{"gateway", "worker"} {
		var version, detail string
		var started, last time.Time
		err := s.Store.DB.QueryRow(r.Context(), `SELECT version,started_at,last_seen,detail FROM services_heartbeat WHERE name=$1`, name).Scan(&version, &started, &last, &detail)
		item := serviceStatus{Name: name, Status: "unknown", Version: version, UptimeS: 0, LastCheck: nil, Detail: "no heartbeat recorded", Managed: false, Actions: []string{}}
		if name == "worker" {
			item.Status = "down"
		}
		if err == nil {
			item.LastCheck = &last
			item.UptimeS = int64(now.Sub(started).Seconds())
			if item.UptimeS < 0 {
				item.UptimeS = 0
			}
			age := now.Sub(last)
			if age < 45*time.Second {
				item.Status = "up"
			} else {
				item.Status = "down"
				detail = "heartbeat is stale"
			}
			item.Detail = detail
		}
		if name == "gateway" && item.Status == "unknown" {
			item.Status = "up"
			item.Version = "dev"
			item.LastCheck = &now
			item.Detail = "serving"
		}
		services = append(services, item)
	}
	var workerLast *time.Time
	workerOnline := false
	for _, v := range services {
		if v.Name == "worker" {
			workerOnline = v.Status == "up"
			workerLast = v.LastCheck
		}
	}
	pg := serviceStatus{Name: "postgres", Status: "down", Version: "", UptimeS: 0, LastCheck: &now, Detail: "ping failed", Managed: false, Actions: []string{}}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.DB.Ping(ctx); err == nil {
		pg.Status = "up"
		pg.Detail = "connected"
	}
	services = append(services, pg)
	methods := map[string][]string{"codex": {"subscription", "api_key"}, "claude_code": {"subscription", "oauth_token", "api_key", "bedrock", "vertex", "foundry"}, "agy": {"google", "gemini_api_key", "custom_endpoint"}}
	engines := make([]engineStatus, 0, 3)
	for _, name := range []string{"codex", "claude_code", "agy"} {
		var installed bool
		var version string
		_ = s.Store.DB.QueryRow(r.Context(), `SELECT installed,version FROM engine_versions WHERE engine=$1`, name).Scan(&installed, &version)
		engines = append(engines, engineStatus{Engine: name, Installed: installed, Version: version, AuthMethods: methods[name], Capabilities: []string{"agent", "chat"}})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"services": services,
		"engines":  engines,
		"worker":   map[string]any{"online": workerOnline, "last_heartbeat": workerLast},
		"config":   runtimeConfig(s),
	})
}

func (s *Server) refreshEngines(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, http.StatusServiceUnavailable, "system_unavailable", "engine refresh unavailable", nil)
		return
	}
	if err := s.Logins.QueueEngineRefresh(r.Context()); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// runtimeConfig reports the effective, non-secret environment configuration so operators can
// inspect a deployment from the console instead of a shell. Values are read at request time and
// match what the components read (some are fixed at process start).
func runtimeConfig(s *Server) map[string]any {
	return map[string]any{
		"version":                  envString("GW_VERSION", "dev"),
		"listen":                   envString("GW_LISTEN", ":8080"),
		"log_format":               logFormatValue(),
		"log_level":                envString("GW_LOG_LEVEL", "info"),
		"log_stream_level":         envString("GW_LOG_STREAM_LEVEL", "warn"),
		"log_retention":            envString("GW_LOG_RETENTION", "24h"),
		"trace_bodies":             gatewayBodiesEnabled(),
		"task_workers":             envIntValue("GW_TASK_WORKERS", 4),
		"app_max_inflight":         envIntValue("GW_APP_MAX_INFLIGHT", 0),
		"workspace_root":           envString("GW_WORKSPACE_ROOT", ""),
		"workspace_rw_root":        envString("GW_WORKSPACE_RW_ROOT", ""),
		"workspace_copy_max_bytes": envInt64Value("GW_WORKSPACE_COPY_MAX_BYTES", 2<<30),
		"session_retention":        envString("GW_SESSION_RETENTION", "168h"),
		"task_retention":           envString("GW_TASK_RETENTION", "720h"),
		"request_retention":        envString("GW_REQUEST_RETENTION", "2160h"),
		"file_retention":           envString("GW_FILE_RETENTION", "168h"),
		"webhook_allow_private":    webhooks.AllowPrivate(),
		"ready_require_worker":     requireWorker(),
		"shutdown_timeout":         envString("GW_SHUTDOWN_TIMEOUT", "20s"),
		"agent_network":            envString("GW_AGENT_NETWORK", "gw-agents"),
		"runner_image":             envString("GW_RUNNER_IMAGE", "gw-runner:dev"),
		"bifrost_configured":       s.ModelGW != nil,
	}
}

func envString(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envIntValue(key string, fallback int) int {
	if n, err := strconv.Atoi(envString(key, "")); err == nil {
		return n
	}
	return fallback
}

func envInt64Value(key string, fallback int64) int64 {
	if n, err := strconv.ParseInt(envString(key, ""), 10, 64); err == nil {
		return n
	}
	return fallback
}

func logFormatValue() string {
	switch strings.ToLower(envString("GW_LOG_FORMAT", "")) {
	case "json":
		return "json"
	case "text":
		return "text"
	}
	switch strings.ToLower(envString("GW_ENV", "")) {
	case "production", "prod":
		return "json"
	}
	return "text"
}
