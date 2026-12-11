package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// adminLogs returns recent structured logs from the gateway and worker processes.
// Query: limit (1-1000, default 200), service, level, after (id), before (id).
func (s *Server) adminLogs(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			fail(w, r, 400, "invalid_filter", "limit must be between 1 and 1000", nil)
			return
		}
		limit = n
	}
	service := strings.TrimSpace(r.URL.Query().Get("service"))
	level := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("level")))
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	requestID := strings.TrimSpace(r.URL.Query().Get("request_id"))
	after, err := int64Param(r, "after")
	if err != nil {
		fail(w, r, 400, "invalid_filter", "after must be a log id", nil)
		return
	}
	before, err := int64Param(r, "before")
	if err != nil {
		fail(w, r, 400, "invalid_filter", "before must be a log id", nil)
		return
	}
	if after > 0 {
		before = 0
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, clause+"$"+strconv.Itoa(len(args)))
	}
	if service != "" {
		add("service = ", service)
	}
	if level != "" {
		add("level = ", level)
	}
	if taskID != "" {
		add("attrs->>'task_id' = ", taskID)
	}
	if requestID != "" {
		add("attrs->>'request_id' = ", requestID)
	}
	if after > 0 {
		add("id > ", after)
	} else if before > 0 {
		add("id < ", before)
	}
	order := "DESC"
	if after > 0 {
		order = "ASC"
	}
	args = append(args, limit)
	query := `SELECT id, at, level, service, message, attrs FROM log_events WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY id ` + order + ` LIMIT $` + strconv.Itoa(len(args))
	rows, err := s.Store.DB.Query(r.Context(), query, args...)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	logs := []map[string]any{}
	for rows.Next() {
		var id int64
		var at any
		var lvl, svc, message string
		var raw []byte
		if err := rows.Scan(&id, &at, &lvl, &svc, &message, &raw); err != nil {
			internalError(w, r)
			return
		}
		var attrs any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &attrs)
		}
		logs = append(logs, map[string]any{"id": id, "at": at, "level": lvl, "service": svc, "message": message, "attrs": attrs})
	}
	if err := rows.Err(); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"logs": logs, "limit": limit})
}

func int64Param(r *http.Request, name string) (int64, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, nil
	}
	return strconv.ParseInt(raw, 10, 64)
}
