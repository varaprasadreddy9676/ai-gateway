package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

const maxMediaRequestBytes = 2 << 20
const maxMediaResponseBytes = 64 << 20
const maxAudioBytes = 25 << 20

type mediaProvider struct {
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
	provider := &mediaProvider{baseURL: base, model: candidate.Model, engine: candidate.Engine, account: candidate.AccountID}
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
		fail(w, r, 502, "provider_unavailable", "provider request failed", nil)
		return http.StatusBadGateway
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxMediaResponseBytes))
	return resp.StatusCode
}

func (s *Server) recordMedia(r *http.Request, profile, kind, engine, account, model string, started time.Time, status int) {
	errJSON := any(nil)
	if status >= 400 {
		errJSON = mustJSON(map[string]any{"status": status})
	}
	_, _ = s.Store.DB.Exec(r.Context(), `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,started_at,duration_ms,status,error)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, appID(r), profile, kind, engine, account, model, started,
		time.Since(started).Milliseconds(), map[bool]string{true: "succeeded", false: "failed"}[status < 400], errJSON)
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
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxMediaRequestBytes))
	if err != nil {
		fail(w, r, 400, "invalid_request", "request body is too large", nil)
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
	body["model"] = provider.model
	encoded, _ := json.Marshal(body)
	started := time.Now()
	code := s.mediaForward(w, r, provider, "/images/generations", encoded, "application/json")
	s.recordMedia(r, profile, "image", provider.engine, provider.account, provider.model, started, code)
}

// audioTranscriptions forwards an OpenAI-compatible multipart transcription request.
func (s *Server) audioTranscriptions(w http.ResponseWriter, r *http.Request) {
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	if err := r.ParseMultipartForm(maxAudioBytes + (1 << 20)); err != nil {
		fail(w, r, 400, "invalid_request", "expected multipart form data", nil)
		return
	}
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
	content, err := io.ReadAll(io.LimitReader(file, maxAudioBytes))
	if err != nil || len(content) == 0 {
		fail(w, r, 400, "invalid_request", "audio file is empty or too large", nil)
		return
	}
	provider, status, typ, message := s.resolveMediaProvider(r, profile)
	if provider == nil {
		fail(w, r, status, typ, message, nil)
		return
	}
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
	code := s.mediaForward(w, r, provider, "/audio/transcriptions", buf.Bytes(), writer.FormDataContentType())
	s.recordMedia(r, profile, "audio", provider.engine, provider.account, provider.model, started, code)
}
