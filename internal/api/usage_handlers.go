package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/usage"
)

func parseUsageWindow(w string) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	var dur time.Duration
	switch strings.TrimSpace(w) {
	case "15m":
		dur = 15 * time.Minute
	case "1h":
		dur = time.Hour
	case "6h":
		dur = 6 * time.Hour
	case "24h":
		dur = 24 * time.Hour
	case "7d":
		dur = 7 * 24 * time.Hour
	case "30d":
		dur = 30 * 24 * time.Hour
	default:
		return time.Time{}, time.Time{}, false
	}
	return now.Add(-dur), now, true
}

func (s *Server) usageEnhanced(w http.ResponseWriter, r *http.Request) {
	filter := usageFilter(r)
	scopedApp, ok := resolveAppOwnerFilter(w, r, filter.Application)
	if !ok {
		return
	}
	filter.Application = scopedApp

	q := r.URL.Query()
	if win := strings.TrimSpace(q.Get("window")); win != "" {
		from, to, valid := parseUsageWindow(win)
		if !valid {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "window must be 15m, 1h, 6h, 24h, 7d, or 30d", nil)
			return
		}
		if filter.From == "" {
			filter.From = from.Format(time.RFC3339Nano)
		}
		if filter.To == "" {
			filter.To = to.Format(time.RFC3339Nano)
		}
	}
	if filter.CostBasis != "" &&
		filter.CostBasis != usage.CostBasisProviderReported &&
		filter.CostBasis != usage.CostBasisComputed &&
		filter.CostBasis != usage.CostBasisSubscription &&
		filter.CostBasis != usage.CostBasisUnknown {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "invalid cost_basis filter", nil)
		return
	}
	groupBy := strings.TrimSpace(q.Get("group_by"))
	if groupBy != "" && groupBy != "app" && groupBy != "profile" && groupBy != "engine" && groupBy != "account" {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "group_by must be app, profile, engine, or account", nil)
		return
	}

	if id, hasID := auth.IdentityFrom(r.Context()); hasID && id.Role == auth.RoleAppOwner && filter.Application == "" {
		// Scope by allowed app IDs if caller has multiple assigned apps: pick first or aggregate across all.
		if len(id.AppIDs) == 0 {
			fail(w, r, http.StatusForbidden, "forbidden", "no applications assigned", nil)
			return
		}
	}

	out, err := usage.Summary(r.Context(), s.Store, filter)
	if err != nil {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "usage filters are invalid", nil)
		return
	}

	if groupBy == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}

	groups, err := usage.GroupedSummary(r.Context(), s.Store.DB, filter, groupBy, filter.CostBasis)
	if err != nil {
		internalError(w, r)
		return
	}
	if id, hasID := auth.IdentityFrom(r.Context()); hasID && id.Role == auth.RoleAppOwner && groupBy == "app" {
		filtered := groups[:0]
		for _, g := range groups {
			if id.CanAccessApp(g.Key) {
				filtered = append(filtered, g)
			}
		}
		groups = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"requests":            out.Requests,
		"failures":            out.Failures,
		"input_tokens":        out.InputTokens,
		"output_tokens":       out.OutputTokens,
		"cached_read_tokens":  out.CachedReadTokens,
		"cached_write_tokens": out.CachedWriteTokens,
		"cached_input_tokens": out.CachedInputTokens,
		"reasoning_tokens":    out.ReasoningTokens,
		"duration_ms":         out.DurationMS,
		"cost_micros":         out.CostMicros,
		"cost_usd":            out.CostUSD,
		"group_by":            groupBy,
		"groups":              groups,
	})
}

func (s *Server) listPrices(w http.ResponseWriter, r *http.Request) {
	items, err := usage.ListPrices(r.Context(), s.Store.DB)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type priceInput struct {
	Engine                 string  `json:"engine"`
	Model                  string  `json:"model"`
	InputMicrosPer1M       int64   `json:"input_micros_per_1m"`
	OutputMicrosPer1M      int64   `json:"output_micros_per_1m"`
	CachedInputMicrosPer1M int64   `json:"cached_input_micros_per_1m"`
	ReasoningMicrosPer1M   int64   `json:"reasoning_micros_per_1m"`
	EffectiveFrom          *string `json:"effective_from"`
}

func parsePriceInput(w http.ResponseWriter, r *http.Request) (usage.ModelPrice, bool) {
	var in priceInput
	if !decode(w, r, &in) {
		return usage.ModelPrice{}, false
	}
	if strings.TrimSpace(in.Engine) == "" || strings.TrimSpace(in.Model) == "" {
		fail(w, r, http.StatusBadRequest, "invalid_price", "engine and model are required", nil)
		return usage.ModelPrice{}, false
	}
	if in.InputMicrosPer1M < 0 || in.OutputMicrosPer1M < 0 || in.CachedInputMicrosPer1M < 0 || in.ReasoningMicrosPer1M < 0 {
		fail(w, r, http.StatusBadRequest, "invalid_price", "rates must be non-negative", nil)
		return usage.ModelPrice{}, false
	}
	eff := time.Now().UTC()
	if in.EffectiveFrom != nil && strings.TrimSpace(*in.EffectiveFrom) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(*in.EffectiveFrom))
		if err != nil {
			fail(w, r, http.StatusBadRequest, "invalid_price", "effective_from must be RFC3339", nil)
			return usage.ModelPrice{}, false
		}
		eff = t.UTC()
	}
	return usage.ModelPrice{
		Engine:                 strings.TrimSpace(in.Engine),
		Model:                  strings.TrimSpace(in.Model),
		InputMicrosPer1M:       in.InputMicrosPer1M,
		OutputMicrosPer1M:      in.OutputMicrosPer1M,
		CachedInputMicrosPer1M: in.CachedInputMicrosPer1M,
		ReasoningMicrosPer1M:   in.ReasoningMicrosPer1M,
		EffectiveFrom:          eff,
	}, true
}

func (s *Server) createPrice(w http.ResponseWriter, r *http.Request) {
	p, ok := parsePriceInput(w, r)
	if !ok {
		return
	}
	var saved usage.ModelPrice
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		created, err := usage.CreatePrice(txCtx, s.Store, p)
		if err != nil {
			return err
		}
		saved = created
		rawAfter, _ := json.Marshal(saved)
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "model_price.create",
			ResourceType: "model_price",
			ResourceID:   strconv.FormatInt(saved.ID, 10),
			Summary:      "Created price for " + saved.Engine + "/" + saved.Model,
			After:        rawAfter,
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) updatePrice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, r, http.StatusBadRequest, "invalid_price", "invalid price id", nil)
		return
	}
	p, ok := parsePriceInput(w, r)
	if !ok {
		return
	}
	var saved usage.ModelPrice
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		updated, err := usage.UpdatePrice(txCtx, s.Store, id, p)
		if err != nil {
			return err
		}
		saved = updated
		rawAfter, _ := json.Marshal(saved)
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "model_price.update",
			ResourceType: "model_price",
			ResourceID:   strconv.FormatInt(saved.ID, 10),
			Summary:      "Updated price for " + saved.Engine + "/" + saved.Model,
			After:        rawAfter,
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, http.StatusNotFound, "not_found", "price not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deletePrice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, r, http.StatusBadRequest, "invalid_price", "invalid price id", nil)
		return
	}
	var notFound bool
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		ok, err := usage.DeletePrice(txCtx, s.Store, id)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "model_price.delete",
			ResourceType: "model_price",
			ResourceID:   strconv.FormatInt(id, 10),
			Summary:      "Deleted model price #" + strconv.FormatInt(id, 10),
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if notFound {
		fail(w, r, http.StatusNotFound, "not_found", "price not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
