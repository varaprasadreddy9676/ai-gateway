package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const (
	// operationInProgressWindow is how long a started operation is assumed to be still running.
	operationInProgressWindow = 15 * time.Minute
	maxReplayBytes            = 4 << 20
	maxIdempotencyKeyLen      = 200
)

func idempotencyTTL() time.Duration {
	if v, err := time.ParseDuration(strings.TrimSpace(os.Getenv("GW_IDEMPOTENCY_TTL"))); err == nil && v > 0 {
		return v
	}
	return 24 * time.Hour
}

// capturingWriter records a response so it can be replayed. Streams are passed through and marked
// not replayable.
type capturingWriter struct {
	http.ResponseWriter
	status      int
	buf         bytes.Buffer
	overflow    bool
	stream      bool
	wroteHeader bool
}

func (c *capturingWriter) WriteHeader(code int) {
	if !c.wroteHeader {
		c.status = code
		c.wroteHeader = true
		c.stream = strings.HasPrefix(c.Header().Get("Content-Type"), "text/event-stream")
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *capturingWriter) Write(p []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if !c.stream && !c.overflow {
		if c.buf.Len()+len(p) > maxReplayBytes {
			c.overflow = true
			c.buf.Reset()
		} else {
			c.buf.Write(p)
		}
	}
	return c.ResponseWriter.Write(p)
}

func (c *capturingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// idempotent makes a billable direct operation safe to retry. Without an Idempotency-Key the
// handler runs unchanged. With one, the first request runs and its outcome is recorded; a repeat
// with the same payload returns the recorded result (or an explicit "in progress" / "outcome
// unknown" answer) instead of calling the provider again, and a repeat with different content is a
// conflict.
func (s *Server) idempotent(endpoint string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" {
			next(w, r)
			return
		}
		if len(key) > maxIdempotencyKeyLen {
			fail(w, r, 400, "invalid_idempotency_key", "Idempotency-Key must be at most 200 characters", nil)
			return
		}
		limit := currentMediaLimits().AudioBytes + multipartOverheadBytes
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				tooLarge(w, r, "request_too_large", "request exceeds the configured limit", "GW_MEDIA_AUDIO_MAX_BYTES", limit)
				return
			}
			fail(w, r, 400, "invalid_request", "request body could not be read", nil)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		hash := requestHash(endpoint, r.Header.Get("Content-Type"), body)
		app := appID(r)
		tag, err := s.Store.DB.Exec(r.Context(), `INSERT INTO operation_records(application_id,idem_key,endpoint,body_hash,state,expires_at)
			VALUES($1,$2,$3,$4,'started',now()+make_interval(secs=>$5)) ON CONFLICT DO NOTHING`, app, key, endpoint, hash, idempotencyTTL().Seconds())
		if err != nil {
			internalError(w, r)
			return
		}
		if tag.RowsAffected() == 0 {
			s.replayOperation(w, r, app, key, endpoint, hash)
			return
		}
		cw := &capturingWriter{ResponseWriter: w}
		next(cw, r)
		s.finishOperation(r, cw, app, key)
	}
}

func requestHash(endpoint, contentType string, body []byte) []byte {
	// Multipart boundaries differ on every request; normalise them so equal uploads hash equally.
	if i := strings.Index(contentType, "boundary="); i >= 0 {
		boundary := strings.Trim(contentType[i+len("boundary="):], `"`)
		if boundary != "" {
			body = bytes.ReplaceAll(body, []byte(boundary), []byte("B"))
		}
	}
	sum := sha256.New()
	sum.Write([]byte(endpoint + "\n"))
	sum.Write(body)
	return sum.Sum(nil)
}

func (s *Server) finishOperation(r *http.Request, cw *capturingWriter, app, key string) {
	ctx := context.WithoutCancel(r.Context())
	status := cw.status
	if status == 0 {
		status = http.StatusOK
	}
	switch {
	case r.Context().Err() != nil:
		// The caller left (or the deadline passed) while the provider may have been working.
		_, _ = s.Store.DB.Exec(ctx, `UPDATE operation_records SET state='unknown',response_status=$3,updated_at=now() WHERE application_id=$1 AND idem_key=$2`, app, key, status)
	case status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable || (status >= 400 && status < 500):
		// Refused before any provider work was done: a retry with the same key must run again.
		_, _ = s.Store.DB.Exec(ctx, `DELETE FROM operation_records WHERE application_id=$1 AND idem_key=$2`, app, key)
	case status >= 500:
		// A provider failure or timeout may or may not have completed the work: never replay blindly.
		_, _ = s.Store.DB.Exec(ctx, `UPDATE operation_records SET state='unknown',response_status=$3,updated_at=now() WHERE application_id=$1 AND idem_key=$2`, app, key, status)
	default:
		replayable := !cw.stream && !cw.overflow
		var stored any
		if replayable {
			stored = cw.buf.Bytes()
		}
		_, _ = s.Store.DB.Exec(ctx, `UPDATE operation_records SET state='completed',response_status=$3,content_type=$4,response_body=$5,replayable=$6,updated_at=now() WHERE application_id=$1 AND idem_key=$2`,
			app, key, status, cw.Header().Get("Content-Type"), stored, replayable)
	}
}

func (s *Server) replayOperation(w http.ResponseWriter, r *http.Request, app, key, endpoint string, hash []byte) {
	var oldHash, bodyBytes []byte
	var state, contentType, oldEndpoint string
	var status *int
	var replayable bool
	var updated time.Time
	err := s.Store.DB.QueryRow(r.Context(), `SELECT body_hash,state,response_status,content_type,response_body,replayable,updated_at,endpoint FROM operation_records WHERE application_id=$1 AND idem_key=$2`, app, key).
		Scan(&oldHash, &state, &status, &contentType, &bodyBytes, &replayable, &updated, &oldEndpoint)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 409, "operation_in_progress", "the key was just released; retry", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if subtle.ConstantTimeCompare(oldHash, hash) != 1 {
		fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
		return
	}
	details := map[string]any{"operation": key, "status_url": "/v1/operations/" + key}
	switch {
	case state == "completed" && replayable:
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.Header().Set("Idempotent-Replayed", "true")
		w.WriteHeader(*status)
		_, _ = w.Write(bodyBytes)
	case state == "completed":
		fail(w, r, 409, "operation_completed_not_replayable", "the operation completed but its result is not stored (stream or oversized); submit a new request with a new key", details)
	case state == "started" && time.Since(updated) < operationInProgressWindow:
		w.Header().Set("Retry-After", "2")
		fail(w, r, 409, "operation_in_progress", "the operation is still running; poll the status URL", details)
	default:
		fail(w, r, 409, "operation_outcome_unknown", "the operation may or may not have completed; it was not repeated to avoid a duplicate charge", details)
	}
}

// getOperation reports what the gateway knows about an operation started with an Idempotency-Key.
func (s *Server) getOperation(w http.ResponseWriter, r *http.Request) {
	var endpoint, state string
	var status *int
	var created, updated time.Time
	err := s.Store.DB.QueryRow(r.Context(), `SELECT endpoint,state,response_status,created_at,updated_at FROM operation_records WHERE application_id=$1 AND idem_key=$2`, appID(r), chi.URLParam(r, "key")).
		Scan(&endpoint, &state, &status, &created, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "no operation is recorded for this key", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if state == "started" && time.Since(updated) >= operationInProgressWindow {
		state = "unknown"
	}
	out := map[string]any{"key": chi.URLParam(r, "key"), "endpoint": endpoint, "state": state, "created_at": created, "updated_at": updated}
	if status != nil {
		out["status_code"] = *status
	}
	writeJSON(w, http.StatusOK, out)
}

// requestDeadline lets a client bound the whole request, queue and provider backoff included, with
// X-Request-Timeout-Ms. The limit is capped by GW_MAX_REQUEST_TIMEOUT_MS (default 10 minutes).
func requestDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(r.Header.Get("X-Request-Timeout-Ms"))
		if raw == "" {
			next.ServeHTTP(w, r)
			return
		}
		ms, err := strconv.ParseInt(raw, 10, 64)
		maxMS := envInt64Value("GW_MAX_REQUEST_TIMEOUT_MS", 600_000)
		if err != nil || ms <= 0 {
			fail(w, r, 400, "invalid_deadline", "X-Request-Timeout-Ms must be a positive number of milliseconds", nil)
			return
		}
		if ms > maxMS {
			ms = maxMS
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(ms)*time.Millisecond)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
