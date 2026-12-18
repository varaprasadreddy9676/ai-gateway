package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
)

// Evidence verification. The caller (or its agent) cites sources as typed anchors; the gateway checks
// what it can check mechanically: the source is in scope for the application, its digest still matches,
// the anchor is within bounds and, where a canonical text form exists, the quoted excerpt really is
// there. Whether a claim follows from the excerpt is the caller's business and is never judged here.
// Where the gateway has no canonical representation (pages, spreadsheets other than CSV, audio
// timestamps) the answer is "unverifiable" with the reason, never a silent pass.

type evAnchor struct {
	Type    string `json:"type"` // line | cell | page | timestamp | part
	Start   int    `json:"start,omitempty"`
	End     int    `json:"end,omitempty"`
	Cell    string `json:"cell,omitempty"`
	Sheet   string `json:"sheet,omitempty"`
	Page    int    `json:"page,omitempty"`
	Part    string `json:"part,omitempty"`
	StartMS int64  `json:"start_ms,omitempty"`
	EndMS   int64  `json:"end_ms,omitempty"`
}
type evItem struct {
	ID        string   `json:"id,omitempty"`
	Workspace string   `json:"workspace_id"`
	Path      string   `json:"path"`
	Revision  *int64   `json:"revision,omitempty"`
	Digest    string   `json:"digest,omitempty"`
	Anchor    evAnchor `json:"anchor"`
	Excerpt   string   `json:"excerpt,omitempty"`
}

const evMaxItems, evMaxFileBytes = 200, 8 << 20

func (s *Server) verifyEvidence(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TaskID   string   `json:"task_id"`
		Evidence []evItem `json:"evidence"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Evidence) == 0 || len(in.Evidence) > evMaxItems {
		fail(w, r, 400, "invalid_request", "evidence must contain between 1 and 200 items", map[string]string{"field": "evidence"})
		return
	}
	results := make([]map[string]any, 0, len(in.Evidence))
	counts := map[string]int{}
	cited := []string{}
	for _, it := range in.Evidence {
		status, reason := s.verifyOne(r, it)
		counts[status]++
		res := map[string]any{"status": status, "reason": reason, "workspace_id": it.Workspace, "path": it.Path, "anchor": it.Anchor}
		if it.ID != "" {
			res["id"] = it.ID
		}
		results = append(results, res)
		cited = append(cited, it.Workspace+"/"+it.Path)
	}
	mounted := []map[string]any{}
	if in.TaskID != "" {
		var raw []byte
		err := s.Store.DB.QueryRow(r.Context(), `SELECT COALESCE(input->'workspace_mounts','[]'::jsonb) FROM tasks WHERE id=$1 AND application_id=$2`, in.TaskID, appID(r)).Scan(&raw)
		if err == pgx.ErrNoRows {
			fail(w, r, 404, "not_found", "task not found", nil)
			return
		} else if err != nil {
			internalError(w, r)
			return
		}
		_ = json.Unmarshal(raw, &mounted)
	}
	writeJSON(w, 200, map[string]any{
		"object": "evidence_verification", "results": results, "counts": counts,
		// Three separate sets. Only the mounted set and the model-cited set are known to the gateway.
		"mounted": mounted, "model_cited": cited,
		"observed_reads":  []string{},
		"instrumentation": map[string]any{"observed_reads": false, "note": "the gateway does not observe which files an agent read; do not infer that unlisted files were not read"},
	})
}

func (s *Server) verifyOne(r *http.Request, it evItem) (string, string) {
	p, ok := cleanRelPath(it.Path)
	if !ok {
		return "invalid", "invalid_path"
	}
	var size int64
	var sum string
	var fileRev, wsRev int64
	err := s.Store.DB.QueryRow(r.Context(), `SELECT f.size,f.sha256,f.revision,w.revision FROM workspace_files f JOIN workspaces w ON w.id=f.workspace_id
		WHERE w.id=$1 AND w.application_id=$2 AND w.state='active' AND (w.expires_at IS NULL OR w.expires_at>now()) AND f.path=$3`, it.Workspace, appID(r), p).Scan(&size, &sum, &fileRev, &wsRev)
	if err != nil {
		return "invalid", "source_not_in_scope"
	}
	if it.Revision != nil && *it.Revision != wsRev {
		return "invalid", "revision_changed"
	}
	if it.Digest != "" && it.Digest != sum {
		return "invalid", "digest_mismatch"
	}
	a := it.Anchor
	switch a.Type {
	case "timestamp":
		if a.StartMS < 0 || a.EndMS < a.StartMS {
			return "invalid", "anchor_out_of_bounds"
		}
		return "unverifiable", "no_canonical_representation: timestamps need a transcript or media adapter"
	case "page":
		if a.Page < 1 {
			return "invalid", "anchor_out_of_bounds"
		}
		return s.verifyDerived(r, it, p, sum, "pdf-text")
	case "part":
		if a.Part == "" {
			return "invalid", "anchor_out_of_bounds"
		}
		return s.verifyDerived(r, it, p, sum, "docx")
	case "line", "cell":
	default:
		return "invalid", "unsupported_anchor_type"
	}
	if a.Type == "line" && strings.HasSuffix(strings.ToLower(p), ".docx") {
		return s.verifyDerived(r, it, p, sum, "docx")
	}
	if a.Type == "cell" && strings.HasSuffix(strings.ToLower(p), ".xlsx") {
		return s.verifyDerived(r, it, p, sum, "xlsx")
	}
	if size > evMaxFileBytes {
		return "unverifiable", "source_too_large_to_verify"
	}
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), it.Workspace))
	if err != nil {
		return "unverifiable", "source_content_unavailable"
	}
	defer root.Close()
	f, err := root.Open(p)
	if err != nil {
		return "unverifiable", "source_content_unavailable"
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, evMaxFileBytes+1))
	if err != nil {
		return "unverifiable", "source_content_unavailable"
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "unverifiable", "binary_content"
	}
	if a.Type == "cell" {
		if !strings.HasSuffix(strings.ToLower(p), ".csv") {
			return "unverifiable", "no_canonical_representation: only .csv and .xlsx cells can be checked"
		}
		col, row, ok := parseCellRef(a.Cell)
		if !ok {
			return "invalid", "anchor_out_of_bounds"
		}
		cr := csv.NewReader(bytes.NewReader(data))
		cr.FieldsPerRecord = -1
		recs, err := cr.ReadAll()
		if err != nil {
			return "unverifiable", "csv_unparseable"
		}
		if row > len(recs) || col > len(recs[row-1]) {
			return "invalid", "anchor_out_of_bounds"
		}
		if it.Excerpt != "" && recs[row-1][col-1] != it.Excerpt {
			return "invalid", "excerpt_mismatch"
		}
		return "verified", "anchor_in_bounds" + map[bool]string{true: "_and_excerpt_matches", false: ""}[it.Excerpt != ""]
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if a.Start < 1 || a.End < a.Start || a.End > len(lines) || text == "" {
		return "invalid", "anchor_out_of_bounds"
	}
	if it.Excerpt != "" && !strings.Contains(strings.Join(lines[a.Start-1:a.End], "\n"), strings.ReplaceAll(it.Excerpt, "\r\n", "\n")) {
		return "invalid", "excerpt_mismatch"
	}
	return "verified", "anchor_in_bounds" + map[bool]string{true: "_and_excerpt_matches", false: ""}[it.Excerpt != ""]
}

// parseCellRef turns "B3" into column 2, row 3.
func parseCellRef(s string) (col, row int, ok bool) {
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		col = col*26 + int(s[i]-'A'+1)
		i++
	}
	if i == 0 || i == len(s) || i > 3 {
		return 0, 0, false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, 0, false
		}
		row = row*10 + int(s[i]-'0')
		if row > 1<<20 {
			return 0, 0, false
		}
	}
	return col, row, row >= 1
}

// verifyDerived checks page and spreadsheet anchors against a stored derived artifact for the file's
// current digest. Without one the anchor is unverifiable (derive the document first), never assumed good.
func (s *Server) verifyDerived(r *http.Request, it evItem, p, sum, adapter string) (string, string) {
	art, ok := s.derivedFor(r.Context(), it.Workspace, p, sum, adapter)
	if !ok {
		return "unverifiable", "not_derived: POST /v1/workspaces/{id}/derive first so the anchor has a canonical text"
	}
	a := it.Anchor
	if a.Type == "page" {
		for _, u := range art.Units {
			if u.Page != a.Page {
				continue
			}
			if u.Status == "failed" {
				return "unverifiable", "page_unreadable"
			}
			if u.Status == "empty" {
				return "unverifiable", "page_has_no_text_layer"
			}
			lines := strings.Split(art.Text, "\n")
			for _, sg := range art.Map {
				if sg.Page == a.Page {
					if it.Excerpt != "" && !strings.Contains(strings.Join(lines[sg.StartLine-1:sg.EndLine], "\n"), it.Excerpt) {
						return "invalid", "excerpt_mismatch"
					}
					return "verified", "anchor_in_bounds" + map[bool]string{true: "_and_excerpt_matches", false: ""}[it.Excerpt != ""]
				}
			}
		}
		return "invalid", "anchor_out_of_bounds"
	}
	if a.Type == "part" || a.Type == "line" {
		return verifyDerivedText(art, it)
	}
	ref := strings.ToUpper(a.Cell)
	for _, c := range art.Cells {
		if c.Ref == ref && (a.Sheet == "" || c.Sheet == a.Sheet) {
			if it.Excerpt != "" && c.Value != it.Excerpt {
				return "invalid", "excerpt_mismatch"
			}
			return "verified", "anchor_in_bounds" + map[bool]string{true: "_and_excerpt_matches", false: ""}[it.Excerpt != ""]
		}
	}
	return "invalid", "anchor_out_of_bounds: no such non-empty cell"
}

// verifyDerivedText checks a docx anchor against the derived canonical text: a "part" anchor names a
// part of the part map (body, table:N, header:N, footer:N) and a "line" anchor is a line range of that
// text. The excerpt, when given, must appear inside the anchored lines.
func verifyDerivedText(art docadapt.Artifact, it evItem) (string, string) {
	a := it.Anchor
	lines := strings.Split(art.Text, "\n")
	start, end := a.Start, a.End
	if a.Type == "part" {
		start, end = 0, 0
		for _, sg := range art.Map {
			if sg.Part != a.Part {
				continue
			}
			if start == 0 || sg.StartLine < start {
				start = sg.StartLine
			}
			if sg.EndLine > end {
				end = sg.EndLine
			}
		}
		if start == 0 {
			for _, u := range art.Units {
				if u.Part == a.Part && u.Status != "ok" {
					return "unverifiable", "part_has_no_text: " + u.Reason
				}
			}
			return "invalid", "anchor_out_of_bounds: no such part"
		}
	}
	if art.Text == "" || start < 1 || end < start || end > len(lines) {
		return "invalid", "anchor_out_of_bounds"
	}
	if it.Excerpt != "" && !strings.Contains(strings.Join(lines[start-1:end], "\n"), it.Excerpt) {
		return "invalid", "excerpt_mismatch"
	}
	return "verified", "anchor_in_bounds" + map[bool]string{true: "_and_excerpt_matches", false: ""}[it.Excerpt != ""]
}
