package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	webconsole "github.com/varaprasadreddy9676/ai-gateway/web"
	"net/http"
	"os"
	"strings"
)

type Server struct {
	Store      *store.Store
	AdminToken string
	Tasks      TaskSubmitter
	River      *river.Client[pgx.Tx]
	Logins     *logins.Service
	ModelGW    modelgw.Backend
	Sessions   *sessions.Service
}
type envelope struct {
	Error apiError `json:"error"`
}
type apiError struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details"`
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(requestID, recoverPanic, requestLog)
	r.Get("/healthz", s.health)
	r.Get("/readyz", s.ready)
	r.Get("/console", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/console/", http.StatusTemporaryRedirect)
	})
	r.Handle("/console/*", webconsole.Handler())
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		fail(w, r, http.StatusNotFound, "not_found", "route not found", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		fail(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
	})
	r.Route("/admin/v1", func(r chi.Router) {
		r.Use(s.admin)
		r.Get("/accounts", s.listAccounts)
		r.Get("/accounts/{id}/details", s.accountDetails)
		r.Get("/accounts/{id}/models", s.accountModels)
		r.Post("/accounts/{id}/models/refresh", s.refreshAccountModels)
		r.Get("/models", s.modelsUnion)
		r.Post("/accounts", s.createAccount)
		r.Put("/accounts/{id}", s.updateAccount)
		r.Delete("/accounts/{id}", s.deleteAccount)
		r.Post("/accounts/{id}/login", s.startLogin)
		r.Post("/accounts/{id}/test", s.testAccount)
		r.Post("/accounts/{id}/credentials", s.setCredentials)
		r.Delete("/accounts/{id}/credentials", s.deleteCredentials)
		r.Get("/logins/{sid}", s.getLogin)
		r.Post("/logins/{sid}/input", s.loginInput)
		r.Delete("/logins/{sid}", s.cancelLogin)
		r.Get("/applications", s.listApps)
		r.Get("/applications/{id}/details", s.applicationDetails)
		r.Post("/applications", s.createApp)
		r.Put("/applications/{id}", s.updateApp)
		r.Delete("/applications/{id}", s.deleteApp)
		r.Put("/applications/{id}/webhook", s.setApplicationWebhook)
		r.Delete("/applications/{id}/webhook", s.deleteApplicationWebhook)
		r.Post("/applications/{id}/keys", s.createKey)
		r.Get("/applications/{id}/keys", s.listKeys)
		r.Delete("/keys/{id}", s.revokeKey)
		r.Patch("/keys/{id}", s.updateKey)
		r.Get("/applications/{id}/accounts", s.getApplicationAccounts)
		r.Put("/applications/{id}/accounts", s.allowAccounts)
		r.Post("/profiles", s.createProfile)
		r.Get("/profiles", s.listProfiles)
		r.Put("/profiles/{id}", s.updateProfile)
		r.Delete("/profiles/{id}", s.deleteProfile)
		r.Get("/usage/profiles", s.profileUsage)
		r.Get("/usage", s.usage)
		r.Get("/requests", s.listRequests)
		r.Get("/requests/{id}", s.adminRequestDetails)
		r.Get("/sessions", s.adminSessions)
		r.Delete("/sessions/{id}", s.adminDeleteSession)
		r.Get("/tasks", s.adminTasks)
		r.Get("/tasks/{id}", s.adminTaskDetails)
		r.Get("/tasks/{id}/files/{fileID}", s.adminTaskFileContent)
		r.Post("/tasks/{id}/cancel", s.adminCancelTask)
		r.Get("/activity/series", s.activitySeries)
		r.Get("/overview", s.overview)
		r.Get("/system", s.system)
		r.Get("/logs", s.adminLogs)
		r.Get("/logs/stream", s.streamLogs)
		r.Get("/engines", s.listEngines)
		r.Post("/system/engines/refresh", s.refreshEngines)
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(s.appAuth)
		r.Mount("/files", s.fileRoutes())
		r.Post("/tasks", s.submitTask)
		r.Post("/sessions", s.createSession)
		r.Get("/sessions/{id}", s.getSession)
		r.Delete("/sessions/{id}", s.deleteSession)
		r.Get("/tasks/{id}", s.getTask)
		r.Get("/tasks/{id}/artifacts", s.TaskArtifacts)
		r.Get("/tasks/{id}/events", s.events)
		r.Post("/tasks/{id}/input", s.taskInput)
		r.Delete("/tasks/{id}", s.cancelTask)
		r.Post("/chat/completions", s.chatCompletions)
		r.Post("/embeddings", s.embeddings)
		r.Post("/images/generations", s.imageGenerations)
		r.Post("/audio/transcriptions", s.audioTranscriptions)
		r.Get("/models", s.usableModels)
	})
	return r
}
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := randomID()
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, contextWithID(r, id))
	})
}

// context key is intentionally private to this package.
type requestIDKey struct{}

func contextWithID(r *http.Request, id string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
}
func fail(w http.ResponseWriter, r *http.Request, status int, typ, msg string, details any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{apiError{typ, msg, requestIDFrom(r), details}})
}
func requestIDFrom(r *http.Request) string {
	v, _ := r.Context().Value(requestIDKey{}).(string)
	return v
}
func (s *Server) admin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, e := os.ReadFile(s.AdminToken)
		want := strings.TrimSpace(string(b))
		authorization := r.Header.Get("Authorization")
		validPrefix := strings.HasPrefix(authorization, "Bearer ")
		got := ""
		if validPrefix {
			got = strings.TrimPrefix(authorization, "Bearer ")
		}
		gotHash, wantHash := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
		if e != nil || !validPrefix || want == "" || got == "" || subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
			fail(w, r, 401, "unauthorized", "admin token required", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type appContextKey struct{}

type appKeyContextKey struct{}
type appKeyInfo struct {
	ID        string
	RateLimit int
}

func (s *Server) appAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			fail(w, r, 401, "unauthorized", "application key required", nil)
			return
		}
		raw := strings.TrimPrefix(auth, "Bearer ")
		if !strings.HasPrefix(raw, "gwk_") || len(raw) < 12 {
			fail(w, r, 401, "unauthorized", "invalid application key", nil)
			return
		}
		sum := sha256.Sum256([]byte(raw))
		candidates, e := s.Store.AppKeyHashes(r.Context(), raw[:12])
		if e != nil {
			internalError(w, r)
			return
		}
		app := ""
		var key appKeyInfo
		matched := false
		for _, candidate := range candidates {
			same := subtle.ConstantTimeCompare(candidate.Hash, sum[:])
			if same == 1 {
				app = candidate.ApplicationID
				key = appKeyInfo{ID: candidate.ID, RateLimit: candidate.RateLimit}
				matched = true
			}
		}
		if !matched {
			fail(w, r, 401, "unauthorized", "invalid application key", nil)
			return
		}
		if e = s.Store.MarkAppKeyUsed(r.Context(), app, sum[:]); e != nil {
			internalError(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), appContextKey{}, app)
		ctx = context.WithValue(ctx, appKeyContextKey{}, key)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
func appID(r *http.Request) string { v, _ := r.Context().Value(appContextKey{}).(string); return v }
func appKey(r *http.Request) appKeyInfo {
	v, _ := r.Context().Value(appKeyContextKey{}).(appKeyInfo)
	return v
}
func clientRequestID(r *http.Request) string {
	id := strings.TrimSpace(r.Header.Get("X-Client-Request-ID"))
	if id == "" {
		id = strings.TrimSpace(r.Header.Get("X-Request-ID"))
	}
	if len(id) > 255 {
		id = id[:255]
	}
	return id
}
func gatewayBodiesEnabled() bool {
	if value, ok := os.LookupEnv("GW_TRACE_BODIES"); ok {
		return strings.EqualFold(strings.TrimSpace(value), "1") || strings.EqualFold(strings.TrimSpace(value), "true") || strings.EqualFold(strings.TrimSpace(value), "yes") || strings.EqualFold(strings.TrimSpace(value), "on")
	}
	env := strings.ToLower(strings.TrimSpace(os.Getenv("GW_ENV")))
	return env != "production" && env != "prod"
}
func (s *Server) saveTaskClientRequestID(r *http.Request, taskID string) {
	if id := clientRequestID(r); id != "" && s.Store != nil && s.Store.DB != nil {
		_, _ = s.Store.DB.Exec(r.Context(), `UPDATE tasks SET client_request_id=$2 WHERE id=$1 AND application_id=$3`, taskID, id, appID(r))
	}
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		fail(w, r, 400, "invalid_request", "invalid JSON request", e.Error())
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func randomID() string      { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}
func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
func randomSecret() string { var b [32]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func exists(ctx context.Context, s *store.Store, q string, args ...any) bool {
	var ok bool
	return s.DB.QueryRow(ctx, q, args...).Scan(&ok) == nil && ok
}
