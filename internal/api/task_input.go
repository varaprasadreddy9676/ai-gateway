package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

// taskInput delivers one line of user input to a running interactive custom task.
func (s *Server) taskInput(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	text := strings.TrimRight(in.Text, "\r\n")
	if strings.TrimSpace(text) == "" || len(text) > 4000 {
		fail(w, r, 400, "invalid_input", "text must be 1-4000 characters", nil)
		return
	}
	id := chi.URLParam(r, "id")
	var status, engine string
	var configRaw []byte
	err := s.Store.DB.QueryRow(r.Context(), `SELECT t.status, COALESCE(a.engine,''), a.config
		FROM tasks t LEFT JOIN accounts a ON a.id=t.account_id
		WHERE t.id=$1 AND t.application_id=$2`, id, appID(r)).Scan(&status, &engine, &configRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if status != "running" {
		fail(w, r, 409, "task_not_running", "task is not running", nil)
		return
	}
	var config map[string]any
	_ = json.Unmarshal(configRaw, &config)
	cfg, cfgErr := engines.ParseCustomConfig(config)
	if engine != "custom" || cfgErr != nil || !cfg.Interactive {
		fail(w, r, 409, "not_interactive", "task does not accept input", nil)
		return
	}
	if _, err := s.Store.DB.Exec(r.Context(), `INSERT INTO task_inputs(task_id,text) VALUES($1,$2)`, id, text); err != nil {
		internalError(w, r)
		return
	}
	_, _ = s.Store.DB.Exec(r.Context(), `INSERT INTO task_events(task_id,type,data) VALUES($1,'input',$2)`, id, mustJSON(map[string]string{"text": text}))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}
