package api

import (
	"net/http"
	"os"

	"github.com/varaprasadreddy9676/ai-gateway/internal/analysis"
)

func (s *Server) analysisRuntime(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, analysis.Discover(os.Getenv))
}

type analysisRequest struct {
	AllowCodeExecution bool   `json:"allow_code_execution"`
	Seed               *int64 `json:"seed,omitempty"`
}

// resolveAnalysis validates input.analysis and returns what is stored on the task.
func (s *Server) resolveAnalysis(w http.ResponseWriter, r *http.Request, a *analysisRequest, writable bool) (map[string]any, bool) {
	rt := analysis.Discover(os.Getenv)
	switch {
	case !rt.Available:
		fail(w, r, 422, "analysis_runtime_unavailable", "this deployment has no pinned analysis runtime: "+rt.Reason, nil)
	case !a.AllowCodeExecution:
		fail(w, r, 400, "code_execution_not_permitted", "the analysis runtime runs generated programs; set input.analysis.allow_code_execution to true to permit that for this task", map[string]string{"field": "input.analysis.allow_code_execution"})
	case writable:
		fail(w, r, 400, "invalid_task", "analysis tasks read data from read-only mounts and write to /out; workspace_write and workspace_copy are not allowed", nil)
	default:
		return map[string]any{"image": rt.Image, "image_digest": rt.ImageDigest, "seed": a.Seed, "allow_code_execution": true}, true
	}
	return nil, false
}
