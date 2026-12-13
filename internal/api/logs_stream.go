package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// streamLogs serves new persisted log records over Server-Sent Events. Without an id it starts at
// the current maximum, so a client gets live records rather than the whole retained history.
func (s *Server) streamLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, r, 500, "stream_unsupported", "streaming unsupported", nil)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	last, _ := strconv.ParseInt(strings.TrimSpace(r.Header.Get("Last-Event-ID")), 10, 64)
	if raw := r.URL.Query().Get("after"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			last = parsed
		}
	}
	if last == 0 {
		_ = s.Store.DB.QueryRow(r.Context(), `SELECT COALESCE(max(id),0) FROM log_events`).Scan(&last)
	}
	// Establish the cursor before announcing readiness so the first live event cannot be skipped.
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	service := strings.TrimSpace(r.URL.Query().Get("service"))
	level := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("level")))
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	requestID := strings.TrimSpace(r.URL.Query().Get("request_id"))

	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		case <-poll.C:
			where := []string{"id > $1"}
			args := []any{last}
			if service != "" {
				args = append(args, service)
				where = append(where, "service=$"+strconv.Itoa(len(args)))
			}
			if level != "" {
				args = append(args, level)
				where = append(where, "level=$"+strconv.Itoa(len(args)))
			}
			if taskID != "" {
				args = append(args, taskID)
				where = append(where, "attrs->>'task_id'=$"+strconv.Itoa(len(args)))
			}
			if requestID != "" {
				args = append(args, requestID)
				where = append(where, "attrs->>'request_id'=$"+strconv.Itoa(len(args)))
			}
			query := `SELECT id, at, level, service, message, attrs FROM log_events WHERE ` +
				strings.Join(where, " AND ") + ` ORDER BY id LIMIT 200`
			rows, err := s.Store.DB.Query(r.Context(), query, args...)
			if err != nil {
				return
			}
			for rows.Next() {
				var id int64
				var at any
				var lvl, svc, message string
				var attrs []byte
				if rows.Scan(&id, &at, &lvl, &svc, &message, &attrs) != nil {
					continue
				}
				var decoded any
				if len(attrs) > 0 {
					_ = json.Unmarshal(attrs, &decoded)
				}
				payload, _ := json.Marshal(map[string]any{"id": id, "at": at, "level": lvl, "service": svc, "message": message, "attrs": decoded})
				_, _ = fmt.Fprintf(w, "id: %d\nevent: log\ndata: %s\n\n", id, payload)
				last = id
			}
			rows.Close()
			flusher.Flush()
		}
	}
}
