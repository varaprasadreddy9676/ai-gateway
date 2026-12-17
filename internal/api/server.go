package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/metrics"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/workspace"
	webconsole "github.com/varaprasadreddy9676/ai-gateway/web"
)

type Server struct {
	Store            *store.Store
	AdminToken       string
	Tasks            TaskSubmitter
	River            *river.Client[pgx.Tx]
	Logins           *logins.Service
	ModelGW          modelgw.Backend
	Sessions         *sessions.Service
	Metrics          *metrics.Collector
	Auth             *auth.OIDCProvider
	WorkspaceApplier workspace.ACLApplier

	authOnce sync.Once
	authRL   *ipRateLimiters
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
	r.Use(requestID, traceMiddleware, recoverPanic, s.requestLog)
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
		r.Get("/auth/config", s.authConfig)
		r.Get("/auth/login", s.authLogin)
		r.Get("/auth/callback", s.authCallback)
		r.Post("/auth/token", s.authTokenLogin)

		r.Group(func(r chi.Router) {
			r.Use(s.admin)
			r.With(requireTier(tierSelf)).Get("/me", s.authMe)
			r.With(requireTier(tierSelf)).Post("/auth/logout", s.authLogout)

			r.With(requireTier(tierRead)).Get("/accounts", s.listAccounts)
			r.With(requireTier(tierRead)).Get("/accounts/{id}/details", s.accountDetails)
			r.With(requireTier(tierRead)).Get("/accounts/{id}/models", s.accountModels)
			r.With(requireTier(tierOperate)).Post("/accounts/{id}/models/refresh", s.refreshAccountModels)
			r.With(requireTier(tierRead)).Get("/models", s.modelsUnion)
			r.With(requireTier(tierOperate)).Post("/accounts", s.createAccount)
			r.With(requireTier(tierOperate)).Put("/accounts/{id}", s.updateAccount)
			r.With(requireTier(tierOperate)).Delete("/accounts/{id}", s.deleteAccount)
			r.With(requireTier(tierOperate)).Post("/accounts/{id}/login", s.startLogin)
			r.With(requireTier(tierOperate)).Post("/accounts/{id}/test", s.testAccount)
			r.With(requireTier(tierOperate)).Post("/accounts/{id}/credentials", s.setCredentials)
			r.With(requireTier(tierOperate)).Delete("/accounts/{id}/credentials", s.deleteCredentials)
			r.With(requireTier(tierRead)).Get("/logins/{sid}", s.getLogin)
			r.With(requireTier(tierOperate)).Post("/logins/{sid}/input", s.loginInput)
			r.With(requireTier(tierOperate)).Delete("/logins/{sid}", s.cancelLogin)

			r.With(requireTier(tierAppRead)).Get("/applications", s.listApps)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/details", s.applicationDetails)
			r.With(requireTier(tierOperate)).Post("/applications", s.createApp)
			r.With(requireTier(tierOperate)).Put("/applications/{id}", s.updateApp)
			r.With(requireTier(tierOperate)).Delete("/applications/{id}", s.deleteApp)
			r.With(requireTier(tierOperate)).Put("/applications/{id}/webhook", s.setApplicationWebhook)
			r.With(requireTier(tierOperate)).Delete("/applications/{id}/webhook", s.deleteApplicationWebhook)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/webhooks/deliveries", s.listWebhookDeliveries)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/webhooks/deliveries/{deliveryID}", s.getWebhookDelivery)
			r.With(requireTier(tierAdmin)).Post("/applications/{id}/webhooks/deliveries/{deliveryID}/retry", s.retryWebhookDelivery)
			r.With(requireTier(tierAdmin)).Post("/applications/{id}/webhooks/rotate-secret", s.rotateWebhookSecret)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/webhooks/health", s.webhookHealth)
			r.With(requireTier(tierAppOwnerOperate)).Post("/applications/{id}/keys", s.createKey)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/keys", s.listKeys)
			r.With(requireTier(tierAppOwnerOperate)).Delete("/keys/{id}", s.revokeKey)
			r.With(requireTier(tierAppOwnerOperate)).Patch("/keys/{id}", s.updateKey)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/accounts", s.getApplicationAccounts)
			r.With(requireTier(tierAppOwnerOperate)).Put("/applications/{id}/accounts", s.allowAccounts)
			r.With(requireTier(tierAppRead)).Get("/applications/{id}/workspace-access", s.getWorkspaceAccess)
			r.With(requireTier(tierAdmin)).Post("/applications/{id}/workspace-access/apply", s.applyWorkspaceAccess)

			r.With(requireTier(tierOperate)).Post("/profiles", s.createProfile)
			r.With(requireTier(tierRead)).Get("/profiles", s.listProfiles)
			r.With(requireTier(tierOperate)).Put("/profiles/{id}", s.updateProfile)
			r.With(requireTier(tierOperate)).Delete("/profiles/{id}", s.deleteProfile)
			r.With(requireTier(tierRead)).Get("/profiles/{id}/revisions", s.listProfileRevisions)
			r.With(requireTier(tierRead)).Get("/profiles/{id}/revisions/{rev}", s.getProfileRevision)
			r.With(requireTier(tierRead)).Post("/profiles/{id}/compare", s.compareProfileRevisions)
			r.With(requireTier(tierOperate)).Post("/profiles/{id}/rollback", s.rollbackProfile)

			r.With(requireTier(tierAppRead)).Get("/usage/profiles", s.profileUsage)
			r.With(requireTier(tierRead)).Get("/usage/prices", s.listPrices)
			r.With(requireTier(tierAdmin)).Post("/usage/prices", s.createPrice)
			r.With(requireTier(tierAdmin)).Put("/usage/prices/{id}", s.updatePrice)
			r.With(requireTier(tierAdmin)).Delete("/usage/prices/{id}", s.deletePrice)
			r.With(requireTier(tierAppRead)).Get("/usage", s.usageEnhanced)
			r.With(requireTier(tierAppRead)).Get("/requests", s.listRequests)
			r.With(requireTier(tierAppRead)).Get("/requests/{id}", s.adminRequestDetails)
			r.With(requireTier(tierAppRead)).Get("/sessions", s.adminSessions)
			r.With(requireTier(tierOperate)).Delete("/sessions/{id}", s.adminDeleteSession)
			r.With(requireTier(tierAppRead)).Get("/tasks", s.adminTasks)
			r.With(requireTier(tierAppRead)).Get("/tasks/{id}", s.adminTaskDetails)
			r.With(requireTier(tierAppRead)).Get("/tasks/{id}/files/{fileID}", s.adminTaskFileContent)
			r.With(requireTier(tierOperate)).Post("/tasks/{id}/cancel", s.adminCancelTask)

			r.With(requireTier(tierRead)).Get("/activity/series", s.activitySeries)
			r.With(requireTier(tierRead)).Get("/overview", s.overview)
			r.With(requireTier(tierRead)).Get("/system", s.system)
			r.With(requireTier(tierRead)).Get("/logs", s.adminLogs)
			r.With(requireTier(tierRead)).Get("/logs/stream", s.streamLogs)
			r.With(requireTier(tierRead)).Get("/engines", s.listEngines)
			r.With(requireTier(tierAdmin)).Post("/system/engines/refresh", s.refreshEngines)
			r.With(requireTier(tierAppRead)).Get("/audit", s.listAudit)
			r.With(requireTier(tierAppRead)).Get("/audit/{id}", s.getAudit)
			r.With(requireTier(tierRead)).Get("/observability/summary", s.obsSummary)
			r.With(requireTier(tierRead)).Get("/observability/series", s.obsSeries)
			r.With(requireTier(tierRead)).Get("/observability/breakdown", s.obsBreakdown)
		})
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(s.appAuth)
		r.Use(requestDeadline)
		r.Use(correlation)
		r.Get("/correlations/{id}", s.getCorrelation)
		r.Delete("/cache", s.purgeCache)
		r.Post("/templates", s.createTemplate)
		r.Get("/templates", s.listTemplates)
		r.Get("/templates/{id}", s.getTemplate)
		r.Post("/templates/{id}/versions", s.addTemplateVersion)
		r.Get("/templates/{id}/diff", s.diffTemplateVersions)
		r.Post("/templates/{id}/versions/{version}/validate", s.templateVersionAction("validate"))
		r.Post("/templates/{id}/versions/{version}/publish", s.templateVersionAction("publish"))
		r.Post("/templates/{id}/versions/{version}/retire", s.templateVersionAction("retire"))
		r.Get("/document-adapters", s.listDocumentAdapters)
		r.Post("/workspaces/{id}/derive", s.deriveDocument)
		r.Post("/workspaces/{id}/import", s.importWorkspaceFile)
		r.Get("/workspaces/{id}/derivations/{did}", s.getDerivation)
		r.Get("/analysis/runtime", s.analysisRuntime)
		r.Post("/evidence/verify", s.verifyEvidence)
		r.Post("/workspaces", s.idempotent("/v1/workspaces", s.createWorkspace))
		r.Get("/workspaces", s.listWorkspaces)
		r.Get("/workspaces/{id}", s.getWorkspace)
		r.Patch("/workspaces/{id}", s.updateWorkspace)
		r.Delete("/workspaces/{id}", s.deleteWorkspace)
		r.Get("/workspaces/{id}/tree", s.workspaceTree)
		r.Get("/workspaces/{id}/files/*", s.workspaceRead)
		r.Put("/workspaces/{id}/files/*", s.workspaceWrite)
		r.Delete("/workspaces/{id}/files/*", s.workspaceDeleteFile)
		r.Post("/workspaces/{id}/sync/plan", s.syncPlan)
		r.Put("/workspaces/{id}/sync/stage/{sha}", s.syncStage)
		r.Post("/workspaces/{id}/sync/commit", s.syncCommit)
		r.Post("/workspaces/{id}/revisions", s.retainRevision)
		r.Get("/workspaces/{id}/revisions", s.listRetainedRevisions)
		r.Delete("/workspaces/{id}/revisions/{rev}", s.releaseRevision)
		r.Post("/workspaces/{id}/append/*", s.workspaceAppend)
		r.Get("/audio/transcriptions/stream/capabilities", s.liveTranscriptionCapabilities)
		r.Post("/audio/transcriptions/stream", s.liveTranscriptionStream)
		r.Post("/batches", s.idempotent("/v1/batches", s.createBatch))
		r.Get("/batches/{id}", s.getBatch)
		r.Get("/batches/{id}/items", s.listBatchItems)
		r.Get("/batches/{id}/results", s.batchResults)
		r.Get("/batches/{id}/events", s.batchEvents)
		r.Post("/batches/{id}/cancel", s.cancelBatch)
		r.Post("/batches/{id}/retry", s.retryBatchItems)
		r.Mount("/files", s.fileRoutes())
		r.Post("/snapshots", s.createSnapshot)
		r.Get("/snapshots/{id}", s.getSnapshot)
		r.Delete("/snapshots/{id}", s.revokeSnapshot)
		r.Post("/tasks", s.submitTask)
		r.Post("/sessions", s.createSession)
		r.Get("/sessions/{id}", s.getSession)
		r.Post("/sessions/{id}/messages", s.sessionMessage)
		r.Get("/profiles/{profile}/capabilities", s.profileCapabilities)
		r.Post("/profiles/{profile}/preflight", s.profilePreflight)
		r.Delete("/sessions/{id}", s.deleteSession)
		r.Get("/tasks/{id}", s.getTask)
		r.Get("/tasks/{id}/artifacts", s.TaskArtifacts)
		r.Get("/tasks/{id}/events", s.events)
		r.Post("/tasks/{id}/input", s.taskInput)
		r.Delete("/tasks/{id}", s.cancelTask)
		r.Post("/tasks/{id}/cancel", s.cancelTaskIdempotent)
		r.Post("/chat/completions", s.idempotent("/v1/chat/completions", s.cached(s.chatCompletions)))
		r.Post("/responses", s.idempotent("/v1/responses", s.responses))
		r.Post("/embeddings", s.idempotent("/v1/embeddings", s.embeddings))
		r.Post("/images/generations", s.idempotent("/v1/images/generations", s.imageGenerations))
		r.Post("/rerank", s.idempotent("/v1/rerank", s.rerank))
		r.Post("/audio/transcriptions", s.idempotent("/v1/audio/transcriptions", s.audioTranscriptions))
		r.Post("/audio/translations", s.idempotent("/v1/audio/translations", s.audioTranslations))
		r.Post("/audio/speech", s.audioSpeech) // not idempotency-wrapped: replay would store generated audio
		r.Post("/moderations", s.idempotent("/v1/moderations", s.moderations))
		r.Post("/images/edits", s.idempotent("/v1/images/edits", s.imageEdits))
		r.Get("/operations/{key}", s.getOperation)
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
	// Content tracing is opt-in: prompts and responses are not stored unless GW_TRACE_BODIES is true.
	return false
}
func (s *Server) saveTaskClientRequestID(r *http.Request, taskID string) {
	if cid := correlationID(r); cid != nil && s.Store != nil && s.Store.DB != nil {
		_, _ = s.Store.DB.Exec(r.Context(), `UPDATE tasks SET correlation_id=$2 WHERE id=$1 AND application_id=$3`, taskID, cid, appID(r))
	}
	if id := clientRequestID(r); id != "" && s.Store != nil && s.Store.DB != nil {
		_, _ = s.Store.DB.Exec(r.Context(), `UPDATE tasks SET client_request_id=$2 WHERE id=$1 AND application_id=$3`, taskID, id, appID(r))
	}
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	limit := int64(2 << 20)
	if v, ok := r.Context().Value(bodyLimitKey{}).(int64); ok && v > 0 {
		limit = v
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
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

// appPayloadRetention returns the application's payload retention in seconds, or nil to inherit
// the operator ceiling. Zero means metadata only.
func (s *Server) appPayloadRetention(ctx context.Context, app string) *int {
	var v *int
	_ = s.Store.DB.QueryRow(ctx, `SELECT payload_retention_seconds FROM applications WHERE id=$1`, app).Scan(&v)
	return v
}

func (s *Server) metadataOnly(r *http.Request) bool {
	v := s.appPayloadRetention(r.Context(), appID(r))
	return v != nil && *v == 0
}
