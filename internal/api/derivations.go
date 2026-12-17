package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
)

func derivedTTL() time.Duration {
	return time.Duration(envInt64Value("GW_DERIVED_TTL_SECONDS", 7*24*3600)) * time.Second
}

func (s *Server) listDocumentAdapters(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"object": "list", "interface_version": 1, "data": docadapt.Registry()})
}

func (s *Server) deriveDocument(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in struct {
		Path       string         `json:"path"`
		Adapter    string         `json:"adapter"`
		Parameters map[string]any `json:"parameters"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, ok := cleanRelPath(in.Path)
	if !ok {
		fail(w, r, 400, "invalid_path", "path must be a plain workspace-relative path", map[string]string{"field": "path"})
		return
	}
	adapter := in.Adapter
	if adapter == "" {
		adapter, ok = docadapt.ForPath(p)
		if !ok {
			fail(w, r, 422, "no_adapter", "no available adapter accepts this file type; see GET /v1/document-adapters", nil)
			return
		}
	}
	rev, ok := docadapt.Revision(adapter)
	if !ok {
		fail(w, r, 422, "adapter_unavailable", "this adapter is not available in this deployment", map[string]string{"adapter": adapter})
		return
	}
	var sum string
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT f.sha256 FROM workspace_files f JOIN workspaces w ON w.id=f.workspace_id WHERE w.id=$1 AND w.application_id=$2 AND w.state='active' AND (w.expires_at IS NULL OR w.expires_at>now()) AND f.path=$3`, id, appID(r), p).Scan(&sum); err != nil {
		fail(w, r, 404, "not_found", "no such file in this workspace", nil)
		return
	}
	params, perr := docadapt.NormalizeParams(adapter, in.Parameters)
	if perr != nil {
		fail(w, r, 400, "invalid_parameters", perr.Error(), map[string]string{"adapter": adapter})
		return
	}
	pd := sha256.Sum256(docadapt.ParamsDigestInput(params))
	paramsDigest := hex.EncodeToString(pd[:])
	var did string
	var complete bool
	err := s.Store.DB.QueryRow(r.Context(), `SELECT id,complete FROM document_derivations WHERE workspace_id=$1 AND source_path=$2 AND source_sha256=$3 AND adapter=$4 AND adapter_revision=$5 AND params_digest=$6 AND expires_at>now()`, id, p, sum, adapter, rev, paramsDigest).Scan(&did, &complete)
	if err == nil {
		writeJSON(w, 200, map[string]any{"id": did, "reused": true, "adapter": adapter, "adapter_revision": rev, "parameters": params, "source_sha256": sum, "complete": complete})
		return
	}
	var count int
	_ = s.Store.DB.QueryRow(r.Context(), `SELECT count(*) FROM document_derivations WHERE workspace_id=$1`, id).Scan(&count)
	if count >= int(envInt64Value("GW_DERIVED_MAX_PER_WORKSPACE", 100)) {
		fail(w, r, 413, "too_many_derivations", "this workspace holds the maximum number of derived artifacts; they expire, or delete the workspace", nil)
		return
	}
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), id))
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Close()
	lim := docadapt.DefaultLimits()
	lim.MaxBytes = envInt64Value("GW_ADAPTER_MAX_BYTES", lim.MaxBytes)
	f, err := root.Open(p)
	if err != nil {
		fail(w, r, 404, "not_found", "the file's content is missing", nil)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, lim.MaxBytes+1))
	f.Close()
	if err != nil {
		internalError(w, r)
		return
	}
	// The adapter runs under a deadline. A parse that ignores it is abandoned; its input is bounded.
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(envInt64Value("GW_ADAPTER_TIMEOUT_SECONDS", 30))*time.Second)
	defer cancel()
	type outcome struct {
		a   docadapt.Artifact
		err error
	}
	began := time.Now()
	ch := make(chan outcome, 1)
	go func() {
		a, e := docadapt.ExtractWith(ctx, adapter, data, lim, params)
		ch <- outcome{a, e}
	}()
	var art docadapt.Artifact
	select {
	case <-ctx.Done():
		fail(w, r, 504, "adapter_timeout", "document preparation exceeded its deadline; nothing was stored", nil)
		return
	case o := <-ch:
		if errors.Is(o.err, docadapt.ErrTooLarge) {
			tooLarge(w, r, "document_too_large", "the document exceeds an adapter limit", "GW_ADAPTER_MAX_BYTES", lim.MaxBytes)
			return
		}
		if o.err != nil {
			fail(w, r, 422, "document_unreadable", o.err.Error(), nil)
			return
		}
		art = o.a
	}
	art.SourceSHA256 = sum
	blob, _ := json.Marshal(art)
	if len(blob) > 16<<20 {
		tooLarge(w, r, "artifact_too_large", "the derived artifact is too large to store", "", 16<<20)
		return
	}
	did = "drv_" + randomID()
	if _, err := s.Store.DB.Exec(r.Context(), `INSERT INTO document_derivations(id,workspace_id,source_path,source_sha256,adapter,adapter_revision,params_digest,complete,artifact,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`, did, id, p, sum, adapter, rev, paramsDigest, art.Complete, blob, time.Now().Add(derivedTTL())); err != nil {
		internalError(w, r)
		return
	}
	local := true
	for _, i := range docadapt.Registry() {
		if i.Name == adapter {
			local = i.Local
		}
	}
	// usage record: what was processed, where, and for how long (no document content)
	usage := map[string]any{"bytes_in": len(data), "duration_ms": time.Since(began).Milliseconds(), "local": local, "units": len(art.Units), "pricing": "see GET /v1/document-adapters"}
	slog.Info("document derived", "workspace", id, "adapter", adapter, "adapter_revision", rev, "bytes", len(data), "duration_ms", time.Since(began).Milliseconds(), "local", local, "complete", art.Complete)
	writeJSON(w, 201, map[string]any{"id": did, "reused": false, "adapter": adapter, "adapter_revision": rev, "parameters": params, "source_sha256": sum, "complete": art.Complete, "units": art.Units, "usage": usage})
}

func (s *Server) getDerivation(w http.ResponseWriter, r *http.Request) {
	var blob []byte
	var path, sum string
	var exp time.Time
	err := s.Store.DB.QueryRow(r.Context(), `SELECT d.artifact,d.source_path,d.source_sha256,d.expires_at FROM document_derivations d JOIN workspaces w ON w.id=d.workspace_id
		WHERE d.id=$1 AND w.id=$2 AND w.application_id=$3 AND w.state='active'`, chi.URLParam(r, "did"), chi.URLParam(r, "id"), appID(r)).Scan(&blob, &path, &sum, &exp)
	if err != nil || time.Now().After(exp) {
		fail(w, r, 404, "not_found", "derived artifact not found or expired", nil)
		return
	}
	var cur string
	if s.Store.DB.QueryRow(r.Context(), `SELECT sha256 FROM workspace_files WHERE workspace_id=$1 AND path=$2`, chi.URLParam(r, "id"), path).Scan(&cur) != nil || cur != sum {
		fail(w, r, 410, "derivation_stale", "the source changed after this artifact was derived; derive it again", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(blob)
}

// derivedFor returns a stored artifact for a file, if one exists for its current digest.
func (s *Server) derivedFor(ctx context.Context, ws, path, sum, adapter string) (docadapt.Artifact, bool) {
	var blob []byte
	if s.Store.DB.QueryRow(ctx, `SELECT artifact FROM document_derivations WHERE workspace_id=$1 AND source_path=$2 AND source_sha256=$3 AND adapter=$4 AND expires_at>now() ORDER BY created_at DESC LIMIT 1`, ws, path, sum, adapter).Scan(&blob) != nil {
		return docadapt.Artifact{}, false
	}
	var a docadapt.Artifact
	return a, json.Unmarshal(blob, &a) == nil
}
