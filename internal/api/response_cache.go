package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Opt-in response reuse for deterministic, side-effect-free chat requests. It is separate from the
// upstream prompt cache: provider cached tokens are reported as before, while a reuse here is
// recorded as kind cache_hit with the tokens it avoided as an estimate (unit saved_tokens).
//
// Eligible: the application has response_cache_ttl_seconds > 0, the request is not streamed, has no
// tools, is deterministic (temperature explicitly 0, unless X-Gateway-Cache-Nondeterministic: accept
// is sent) and the application keeps payloads (payload_retention_seconds is not 0). Failures,
// refusals and truncated or invalid outputs are never stored: only 200 responses are.

func cacheMaxEntries() int64  { return envInt64Value("GW_CACHE_MAX_ENTRIES", 1000) }
func cacheMaxEntryBytes() int { return int(envInt64Value("GW_CACHE_MAX_ENTRY_BYTES", 256<<10)) }
func cacheMaxTTL() int        { return int(envInt64Value("GW_CACHE_MAX_TTL_SECONDS", 86400)) }

type flight struct {
	done   chan struct{}
	status int
	body   []byte
}

var (
	flightsMu sync.Mutex
	flights   = map[string]*flight{}
)

// cached wraps the chat handler.
func (s *Server) cached(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ttl, retention int
		var retentionPtr *int
		if err := s.Store.DB.QueryRow(r.Context(), `SELECT response_cache_ttl_seconds, payload_retention_seconds FROM applications WHERE id=$1`, appID(r)).Scan(&ttl, &retentionPtr); err != nil || ttl <= 0 {
			next(w, r)
			return
		}
		if retentionPtr != nil {
			retention = *retentionPtr
			if retention == 0 {
				next(w, r) // metadata-only applications never have content stored
				return
			}
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if err != nil {
			fail(w, r, 400, "invalid_request", "request body could not be read", nil)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		key, ok := s.cacheKey(r, raw)
		if !ok {
			next(w, r)
			return
		}
		var named struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw, &named)
		profile := named.Model
		app := appID(r)
		if body, in, out, hit := s.cacheLookup(r.Context(), app, key); hit {
			s.serveCacheHit(w, r, profile, body, in, out)
			return
		}
		// Concurrent identical misses share one execution. A waiter that leaves does not affect others.
		fk := app + "/" + key
		flightsMu.Lock()
		if f, running := flights[fk]; running {
			flightsMu.Unlock()
			select {
			case <-f.done:
				if f.status == http.StatusOK {
					var parsed struct {
						Usage *chatUsage `json:"usage"`
					}
					_ = json.Unmarshal(f.body, &parsed)
					var in, out int64
					if parsed.Usage != nil {
						in, out = int64(parsed.Usage.PromptTokens), int64(parsed.Usage.CompletionTokens)
					}
					s.serveCacheHit(w, r, profile, f.body, in, out)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(raw)) // the leader failed: run our own attempt
				next(w, r)
				return
			case <-r.Context().Done():
				return
			}
		}
		f := &flight{done: make(chan struct{})}
		flights[fk] = f
		flightsMu.Unlock()
		defer func() {
			flightsMu.Lock()
			delete(flights, fk)
			flightsMu.Unlock()
			close(f.done)
		}()
		rec := newBufferedResponse()
		next(rec, r)
		f.status, f.body = rec.status, rec.body.Bytes()
		if rec.status == http.StatusOK && r.Context().Err() == nil && rec.body.Len() <= cacheMaxEntryBytes() {
			var parsed struct {
				Usage *chatUsage `json:"usage"`
			}
			_ = json.Unmarshal(rec.body.Bytes(), &parsed)
			var in, out int64
			if parsed.Usage != nil {
				in, out = int64(parsed.Usage.PromptTokens), int64(parsed.Usage.CompletionTokens)
			}
			if ttl > cacheMaxTTL() {
				ttl = cacheMaxTTL()
			}
			s.cacheStore(r.Context(), app, key, profile, ttl, rec.body.Bytes(), in, out)
		}
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.Header().Set("X-Gateway-Cache", "miss")
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
	}
}

// cacheKey builds the identity of an eligible request, or reports that it is not eligible.
func (s *Server) cacheKey(r *http.Request, raw []byte) (string, bool) {
	var req map[string]json.RawMessage
	if json.Unmarshal(raw, &req) != nil {
		return "", false
	}
	if string(req["stream"]) == "true" {
		return "", false
	}
	if t := string(req["tools"]); t != "" && t != "null" && t != "[]" {
		return "", false // tools can have effects or read mutable state
	}
	deterministic := string(req["temperature"]) == "0" || string(req["temperature"]) == "0.0"
	if !deterministic && !strings.EqualFold(r.Header.Get("X-Gateway-Cache-Nondeterministic"), "accept") {
		return "", false
	}
	var profile string
	_ = json.Unmarshal(req["model"], &profile)
	if profile == "" {
		return "", false
	}
	// The profile revision: any change to the profile or its targets changes this digest.
	var revision string
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT md5(row_to_json(p)::text || COALESCE((SELECT string_agg(row_to_json(t)::text, ',' ORDER BY t.position) FROM profile_targets t WHERE t.profile_id=p.id), '')) FROM profiles p WHERE p.name=$1`, profile).Scan(&revision); err != nil {
		return "", false
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		return "", false
	}
	h := sha256.New()
	for _, part := range []string{appID(r), r.Header.Get("X-Cache-Scope"), r.Header.Get("X-Cache-Context-Version"), revision, canonical} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// canonicalJSON re-encodes JSON with sorted keys so equivalent requests share an identity.
func canonicalJSON(raw []byte) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	out, err := json.Marshal(v) // encoding/json sorts map keys
	return string(out), err
}

func (s *Server) cacheLookup(ctx context.Context, app, key string) ([]byte, int64, int64, bool) {
	var body []byte
	var in, out int64
	err := s.Store.DB.QueryRow(ctx, `UPDATE response_cache SET hits=hits+1 WHERE application_id=$1 AND key=$2 AND expires_at>now() RETURNING response,saved_input_tokens,saved_output_tokens`, app, key).Scan(&body, &in, &out)
	return body, in, out, err == nil
}

func (s *Server) cacheStore(ctx context.Context, app, key, profile string, ttl int, body []byte, in, out int64) {
	ctx = context.WithoutCancel(ctx)
	_, _ = s.Store.DB.Exec(ctx, `INSERT INTO response_cache(application_id,key,profile,response,saved_input_tokens,saved_output_tokens,size_bytes,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,now()+make_interval(secs=>$8))
		ON CONFLICT (application_id,key) DO UPDATE SET response=EXCLUDED.response,saved_input_tokens=EXCLUDED.saved_input_tokens,saved_output_tokens=EXCLUDED.saved_output_tokens,size_bytes=EXCLUDED.size_bytes,created_at=now(),expires_at=EXCLUDED.expires_at,hits=0`,
		app, key, profile, body, in, out, len(body), float64(ttl))
	// Bounded storage: expired entries go first, then the oldest beyond the per-application cap.
	_, _ = s.Store.DB.Exec(ctx, `DELETE FROM response_cache WHERE application_id=$1 AND (expires_at<=now() OR key IN (SELECT key FROM response_cache WHERE application_id=$1 ORDER BY created_at DESC OFFSET $2))`, app, cacheMaxEntries())
}

func (s *Server) serveCacheHit(w http.ResponseWriter, r *http.Request, profile string, body []byte, in, out int64) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Gateway-Cache", "hit")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	// A hit costs nothing and calls no provider; the avoided tokens are an estimate, reported apart
	// from the provider's own prompt-cache counters.
	s.recordMedia(r, profile, "cache_hit", "", "", "", time.Now(), 200, in+out, "saved_tokens")
}

// purgeCache deletes this application's cached responses (optionally only one profile).
func (s *Server) purgeCache(w http.ResponseWriter, r *http.Request) {
	tag, err := s.Store.DB.Exec(r.Context(), `DELETE FROM response_cache WHERE application_id=$1 AND ($2='' OR profile=$2)`, appID(r), r.URL.Query().Get("profile"))
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"purged": tag.RowsAffected()})
}
