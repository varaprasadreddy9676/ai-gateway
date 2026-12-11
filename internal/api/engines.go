package api

import (
	"net/http"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

// listEngines exposes the engine registry so the console and integrations can render choices and
// configuration forms from one authoritative source instead of duplicating hardcoded lists.
func (s *Server) listEngines(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"engines": engines.Engines()})
}
