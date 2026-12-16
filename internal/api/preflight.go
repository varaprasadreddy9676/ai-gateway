package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

// preflightFeatures maps the public feature names to engine capability names.
var preflightFeatures = map[string]string{
	"structured_output": "structuredOutput",
	"tools":             "tools",
	"vision":            "vision",
	"session":           "sessions",
	"workspace_write":   "workspaceWrite",
	"reasoning_effort":  "reasoningEffort",
}

// preflight reasons are stable, sanitized codes. They never name accounts or other tenants.
const (
	reasonPolicyDenied    = "policy_denied"
	reasonUnsupported     = "unsupported"
	reasonUnavailableDep  = "dependency_unavailable"
	reasonTemporary       = "temporarily_unavailable"
	reasonOperationNotFor = "operation_not_supported_by_profile"
)

// backendReadiness reports control-plane dependencies independently: the model gateway (direct
// chat and embeddings) and the OpenAI-compatible media path.
func (s *Server) backendReadiness(ctx context.Context) map[string]string {
	out := map[string]string{"model_gateway": "unavailable", "agent_runner": "ready", "media": "ready"}
	if s.ModelGW != nil {
		hctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := s.ModelGW.Health(hctx); err == nil {
			out["model_gateway"] = "ready"
		}
	}
	if s.Tasks == nil {
		out["agent_runner"] = "unavailable"
	}
	return out
}

type preflightRequest struct {
	Operation  string   `json:"operation"` // chat, embedding, image, audio, task
	Features   []string `json:"features"`
	InputBytes int64    `json:"input_bytes"`
	Streaming  bool     `json:"streaming"`
}

// profilePreflight answers "could this request run?" for a combination of operation and features
// without payload content, a charge, a task or any provider call. It applies the same routing policy
// and capability matching as execution.
func (s *Server) profilePreflight(w http.ResponseWriter, r *http.Request) {
	profile := chi.URLParam(r, "profile")
	var in preflightRequest
	if !decode(w, r, &in) {
		return
	}
	switch in.Operation {
	case "chat", "embedding", "image", "audio", "task":
	default:
		fail(w, r, 400, "invalid_request", "operation must be chat, embedding, image, audio or task", nil)
		return
	}
	var caps []string
	var unknown []string
	for _, f := range in.Features {
		if name, ok := preflightFeatures[strings.TrimSpace(f)]; ok {
			caps = append(caps, name)
		} else if strings.TrimSpace(f) != "streaming" {
			unknown = append(unknown, f)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		fail(w, r, 400, "unknown_feature", "unknown feature name", map[string]any{"features": unknown, "known": knownPreflightFeatures()})
		return
	}
	options, err := router.OptionsWith(r.Context(), s.Store.DB, appID(r), profile, caps)
	if err != nil {
		internalError(w, r)
		return
	}
	if len(options) == 0 {
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	backends := s.backendReadiness(r.Context())
	reasons := map[string]bool{}
	eligible := 0
	for _, o := range options {
		isModel := engines.IsModel(o.Engine)
		wantModel := in.Operation != "task"
		switch {
		case o.Reason == router.ReasonPolicyDenied:
			reasons[reasonPolicyDenied] = true
		case isModel != wantModel && in.Operation != "chat":
			reasons[reasonOperationNotFor] = true
		case strings.HasPrefix(o.Reason, "incompatible_capabilities:"):
			reasons[reasonUnsupported+":"+strings.TrimPrefix(o.Reason, "incompatible_capabilities:")] = true
		case isModel && backends["model_gateway"] != "ready" && (in.Operation == "chat" || in.Operation == "embedding"):
			reasons[reasonUnavailableDep+":model_gateway"] = true
		case (in.Operation == "image" || in.Operation == "audio") && o.Engine != "openai" && o.Engine != "openai_compatible":
			reasons[reasonOperationNotFor] = true
		case o.Reason != "":
			reasons[reasonTemporary] = true
		default:
			eligible++
		}
	}
	codes := make([]string, 0, len(reasons))
	for c := range reasons {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	limitReason := ""
	if in.InputBytes > fs.MaxTaskInputBytes() {
		limitReason = "input_too_large"
	}
	result := "ok"
	switch {
	case limitReason != "":
		result = "rejected"
		codes = append(codes, limitReason)
	case eligible == 0:
		result = "rejected"
	}
	status := "can_run"
	if result != "ok" {
		status = "cannot_run"
		if eligible == 0 && len(codes) > 0 && allTemporary(codes) {
			status = "cannot_run_now"
		}
	}
	writeJSON(w, 200, map[string]any{
		"profile": profile, "operation": in.Operation, "status": status, "eligible_targets": eligible,
		"reasons": codes, "backends": backends, "charged": false, "inference": false,
		"limits": map[string]any{"task_input_bytes": fs.MaxTaskInputBytes(), "file_bytes": fs.MaxFileBytes()},
	})
}

func allTemporary(codes []string) bool {
	for _, c := range codes {
		if c != reasonTemporary && !strings.HasPrefix(c, reasonUnavailableDep) {
			return false
		}
	}
	return true
}

func knownPreflightFeatures() []string {
	out := []string{"streaming"}
	for k := range preflightFeatures {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
