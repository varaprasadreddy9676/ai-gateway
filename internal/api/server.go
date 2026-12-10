package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"net/http"
	"os"
	"strings"
)

type Server struct {
	Store      *store.Store
	AdminToken string
	River      *river.Client[pgx.Tx]
}
type envelope struct {
	Error apiError `json:"error"`
}
type apiError struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details,omitempty"`
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(requestID)
	r.Route("/admin/v1", func(r chi.Router) {
		r.Use(s.admin)
		r.Get("/accounts", s.listAccounts)
		r.Post("/accounts", s.createAccount)
		r.Get("/applications", s.listApps)
		r.Post("/applications", s.createApp)
		r.Post("/applications/{id}/keys", s.createKey)
		r.Delete("/keys/{id}", s.revokeKey)
		r.Put("/applications/{id}/accounts", s.allowAccounts)
		r.Post("/profiles", s.createProfile)
		r.Put("/profiles/{id}", s.updateProfile)
		r.Get("/usage", s.usage)
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(s.appAuth)
		r.Post("/tasks", s.submitTask)
		r.Get("/tasks/{id}", s.getTask)
		r.Get("/tasks/{id}/events", s.events)
		r.Delete("/tasks/{id}", s.cancelTask)
		r.Post("/chat/completions", s.chat)
		r.Get("/models", s.models)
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
		if e != nil || strings.TrimSpace(string(b)) == "" || r.Header.Get("Authorization") != "Bearer "+strings.TrimSpace(string(b)) {
			fail(w, r, 401, "unauthorized", "admin token required", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type appContextKey struct{}

func (s *Server) appAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(raw, "gwk_") {
			fail(w, r, 401, "unauthorized", "application key required", nil)
			return
		}
		sum := sha256.Sum256([]byte(raw))
		var app string
		e := s.Store.DB.QueryRow(r.Context(), `SELECT k.application_id FROM app_keys k JOIN applications a ON a.id=k.application_id WHERE k.key_hash=$1 AND k.revoked_at IS NULL AND NOT a.disabled`, sum[:]).Scan(&app)
		if e != nil {
			fail(w, r, 401, "unauthorized", "invalid application key", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), appContextKey{}, app)))
	})
}
func appID(r *http.Request) string { v, _ := r.Context().Value(appContextKey{}).(string); return v }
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
