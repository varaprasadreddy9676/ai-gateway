package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

// Defaults for media limits. Each can be changed with the environment variable named on the
// mediaLimits fields; the environment value wins over these defaults.
const (
	defaultMediaJSONBytes     = 2 << 20
	defaultMediaResponseBytes = 64 << 20
	defaultAudioBytes         = 25 << 20
	// multipartOverheadBytes is room for form fields and boundaries around the file part.
	multipartOverheadBytes = 1 << 20
)

type mediaLimits struct {
	JSONBytes     int64 // GW_MEDIA_JSON_MAX_BYTES: wire size of a JSON media request
	AudioBytes    int64 // GW_MEDIA_AUDIO_MAX_BYTES: size of one uploaded audio file
	ResponseBytes int64 // GW_MEDIA_RESPONSE_MAX_BYTES: size of a provider response
}

func currentMediaLimits() mediaLimits {
	return mediaLimits{
		JSONBytes:     envInt64Value("GW_MEDIA_JSON_MAX_BYTES", defaultMediaJSONBytes),
		AudioBytes:    envInt64Value("GW_MEDIA_AUDIO_MAX_BYTES", defaultAudioBytes),
		ResponseBytes: envInt64Value("GW_MEDIA_RESPONSE_MAX_BYTES", defaultMediaResponseBytes),
	}
}

func tooLarge(w http.ResponseWriter, r *http.Request, typ, message, limitName string, limit int64) {
	fail(w, r, http.StatusRequestEntityTooLarge, typ, message, map[string]any{"limit": limitName, "limit_bytes": limit, "unit": "bytes"})
}

type mediaProvider struct {
	config  map[string]any
	rerank  bool // the account declares config.supports_rerank
	baseURL string
	apiKey  string
	model   string
	engine  string
	account string
	headers map[string]string
}

// resolveMediaProvider routes a model profile to an OpenAI-compatible account and prepares a
// direct provider request. Images and audio are not proxied through Bifrost: provider support and
// request shapes differ too much, while an OpenAI-compatible base URL is a stable contract.
func (s *Server) resolveMediaProvider(r *http.Request, profile string) (*mediaProvider, int, string, string) {
	candidate, _, err := router.Select(r.Context(), s.Store.DB, appID(r), profile, nil)
	if err != nil {
		if errors.Is(err, router.ErrPolicyDenied) {
			return nil, http.StatusForbidden, "routing_policy_denied", "the routing policy does not allow any target for this request"
		}
		return nil, http.StatusNotFound, "no_eligible_account", "no account can run this profile"
	}
	if candidate.Engine != "openai" && candidate.Engine != "openai_compatible" {
		return nil, http.StatusBadRequest, "unsupported_capability", "images and transcription require an openai or openai_compatible profile target"
	}
	var configRaw []byte
	var authMethod string
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT config, auth_method FROM accounts WHERE id=$1`, candidate.AccountID).Scan(&configRaw, &authMethod); err != nil {
		return nil, http.StatusInternalServerError, "internal", "account lookup failed"
	}
	var config map[string]any
	_ = json.Unmarshal(configRaw, &config)
	base, _ := config["base_url"].(string)
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" && candidate.Engine == "openai" {
		base = "https://api.openai.com/v1"
	}
	if base == "" {
		return nil, http.StatusBadRequest, "invalid_account", "openai_compatible accounts need config.base_url"
	}
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	declared, _ := config["supports_rerank"].(bool)
	provider := &mediaProvider{config: config, baseURL: base, rerank: declared, model: candidate.Model, engine: candidate.Engine, account: candidate.AccountID}
	if authMethod == "api_key" {
		if s.Logins == nil {
			return nil, http.StatusServiceUnavailable, "model_unavailable", "credentials are unavailable"
		}
		key, err := s.Logins.DecryptAPIKey(r.Context(), candidate.AccountID)
		if err != nil {
			return nil, http.StatusServiceUnavailable, "credentials_missing", "the account API key is not configured"
		}
		provider.apiKey = string(key)
	}
	if raw, ok := config["extra_headers"].(map[string]any); ok {
		provider.headers = map[string]string{}
		for name, value := range raw {
			if text, ok := value.(string); ok {
				provider.headers[name] = text
			}
		}
	}
	return provider, 0, "", ""
}

func (s *Server) mediaForward(w http.ResponseWriter, r *http.Request, provider *mediaProvider, path string, body []byte, contentType string) int {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, provider.baseURL+path, bytes.NewReader(body))
	if err != nil {
		fail(w, r, 502, "provider_unavailable", "provider request could not be built", nil)
		return http.StatusBadGateway
	}
	req.Header.Set("Content-Type", contentType)
	if provider.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+provider.apiKey)
	}
	for name, value := range provider.headers {
		req.Header.Set(name, value)
	}
	client := &http.Client{Timeout: 180 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			fail(w, r, 504, "deadline_exceeded", "the request deadline passed before the provider answered", nil)
			return http.StatusGatewayTimeout
		}
		fail(w, r, 502, "provider_unavailable", "provider request failed", nil)
		return http.StatusBadGateway
	}
	defer resp.Body.Close()
	// Read one byte past the limit so an oversized or broken response is never reported as complete.
	limit := currentMediaLimits().ResponseBytes
	payload, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if readErr != nil {
		fail(w, r, 502, "provider_incomplete_response", "provider response was interrupted", nil)
		return http.StatusBadGateway
	}
	if int64(len(payload)) > limit {
		fail(w, r, 502, "provider_response_too_large", "provider response exceeds the configured limit", map[string]any{"limit": "GW_MEDIA_RESPONSE_MAX_BYTES", "limit_bytes": limit, "unit": "bytes"})
		return http.StatusBadGateway
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(payload)
	return resp.StatusCode
}

func (s *Server) recordMedia(r *http.Request, profile, kind, engine, account, model string, started time.Time, status int, units int64, unit string) {
	errJSON := any(nil)
	if status >= 400 {
		errJSON = mustJSON(map[string]any{"status": status})
	}
	var logicalID any
	if id := requestIDFrom(r); id != "" {
		logicalID = id
	}
	usageCtx, usageCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer usageCancel()
	// Provider media pricing is not tracked, so cost stays unknown (NULL), never zero.
	_, err := s.Store.DB.Exec(usageCtx, `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,started_at,duration_ms,status,error,units,unit,logical_request_id,correlation_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT DO NOTHING`, appID(r), profile, kind, nullIfEmpty(engine), nullIfEmpty(account), nullIfEmpty(model), started,
		time.Since(started).Milliseconds(), map[bool]string{true: "succeeded", false: "failed"}[status < 400], errJSON, units, unit, logicalID, correlationID(r))
	if err != nil {
		slog.Error("usage record failed", "kind", kind, "profile", profile, "request_id", requestIDFrom(r), "error", err)
		if s.Metrics != nil {
			s.Metrics.RecordProviderError(engine, "usage_record_failed")
		}
	}
}

// imageGenerations forwards an OpenAI-compatible image request to the selected account.
func (s *Server) imageGenerations(w http.ResponseWriter, r *http.Request) {
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	limits := currentMediaLimits()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limits.JSONBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			tooLarge(w, r, "request_too_large", "JSON request exceeds the configured limit", "GW_MEDIA_JSON_MAX_BYTES", limits.JSONBytes)
			return
		}
		fail(w, r, 400, "invalid_request", "request body could not be read", nil)
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		fail(w, r, 400, "invalid_request", "invalid JSON request", nil)
		return
	}
	profile, _ := body["model"].(string)
	if strings.TrimSpace(profile) == "" {
		fail(w, r, 400, "invalid_request", "model is required", nil)
		return
	}
	provider, status, typ, message := s.resolveMediaProvider(r, profile)
	if provider == nil {
		fail(w, r, status, typ, message, nil)
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	body["model"] = provider.model
	encoded, _ := json.Marshal(body)
	started := time.Now()
	code := s.mediaForward(w, r, provider, "/images/generations", encoded, "application/json")
	s.recordMedia(r, profile, "image", provider.engine, provider.account, provider.model, started, code, imageCount(body), "images")
}

// audioTranscriptions forwards an OpenAI-compatible multipart transcription request.
func (s *Server) audioTranscriptions(w http.ResponseWriter, r *http.Request) {
	s.audioOp(w, r, "/audio/transcriptions", "audio", nil)
}

// audioGate may refuse a request before any audio is sent: it returns the offending field and a reason.
type audioGate func(p *mediaProvider, form map[string][]string) (field, reason string)

func (s *Server) audioOp(w http.ResponseWriter, r *http.Request, path, kind string, gate audioGate) {
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	limits := currentMediaLimits()
	r.Body = http.MaxBytesReader(w, r.Body, limits.AudioBytes+multipartOverheadBytes)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			tooLarge(w, r, "request_too_large", "multipart request exceeds the configured limit", "GW_MEDIA_AUDIO_MAX_BYTES", limits.AudioBytes)
			return
		}
		fail(w, r, 400, "invalid_request", "expected multipart form data", nil)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	profile := r.FormValue("model")
	if strings.TrimSpace(profile) == "" {
		fail(w, r, 400, "invalid_request", "model is required", nil)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		fail(w, r, 400, "invalid_request", "file is required", nil)
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, limits.AudioBytes+1))
	if err != nil || len(content) == 0 {
		fail(w, r, 400, "invalid_request", "audio file is empty or unreadable", nil)
		return
	}
	if int64(len(content)) > limits.AudioBytes {
		tooLarge(w, r, "file_too_large", "audio file exceeds the configured limit", "GW_MEDIA_AUDIO_MAX_BYTES", limits.AudioBytes)
		return
	}
	provider, status, typ, message := s.resolveMediaProvider(r, profile)
	if provider == nil {
		fail(w, r, status, typ, message, nil)
		return
	}
	if gate != nil {
		if field, reason := gate(provider, r.MultipartForm.Value); reason != "" {
			fail(w, r, 400, "unsupported_capability", reason, map[string]string{"field": field})
			return
		}
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for key, values := range r.MultipartForm.Value {
		if key == "model" {
			continue
		}
		for _, value := range values {
			_ = writer.WriteField(key, value)
		}
	}
	_ = writer.WriteField("model", provider.model)
	part, err := writer.CreateFormFile("file", header.Filename)
	if err != nil {
		fail(w, r, 500, "internal", "could not encode audio", nil)
		return
	}
	_, _ = part.Write(content)
	_ = writer.Close()
	started := time.Now()
	code := s.mediaForward(w, r, provider, path, buf.Bytes(), writer.FormDataContentType())
	s.recordMedia(r, profile, kind, provider.engine, provider.account, provider.model, started, code, int64(len(content)), "audio_bytes")
}

// imageCount is the number of images the request asks for (the OpenAI "n" field, default 1).
func imageCount(body map[string]any) int64 {
	if n, ok := body["n"].(float64); ok && n >= 1 {
		return int64(n)
	}
	return 1
}
