package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Execution templates: a named, versioned recipe (profile, instruction text with typed parameters,
// output schema, required mount aliases). Callers supply the domain instructions; the gateway only
// substitutes validated parameters. A template cannot widen what a task may do: tasks built from one
// accept only parameters and the workspace mounts the template names, so there is no field through
// which an override could add tools, network access or privileges.

type tplParam struct {
	Name      string `json:"name"`
	Type      string `json:"type"` // string | number | integer | boolean
	Required  bool   `json:"required"`
	Default   any    `json:"default,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
}

type tplVersion struct {
	Template       string          `json:"template_id"`
	Version        int             `json:"version"`
	Status         string          `json:"status"`
	Profile        string          `json:"profile"`
	Instructions   string          `json:"instructions"`
	Parameters     []tplParam      `json:"parameters"`
	OutputSchema   json.RawMessage `json:"output_schema,omitempty"`
	RequiredMounts []string        `json:"required_mounts"`
	Digest         string          `json:"digest"`
	Limits         tplLimits       `json:"limits"`
}

// tplLimits bound how a template may be used. Zero means unlimited (the gateway-wide limits still apply).
type tplLimits struct {
	MaxRunsPerHour int   `json:"max_runs_per_hour,omitempty"`
	MaxMountBytes  int64 `json:"max_mount_bytes,omitempty"`
}

var tplPlaceholder = regexp.MustCompile(`\{\{([a-z][a-z0-9_]{0,31})\}\}`)

const tplCols = `template_id,version,status,profile,instructions,parameters,output_schema,required_mounts,digest,limits`

func scanTpl(row pgx.Row) (tplVersion, error) {
	var v tplVersion
	var params, schema, limits []byte
	err := row.Scan(&v.Template, &v.Version, &v.Status, &v.Profile, &v.Instructions, &params, &schema, &v.RequiredMounts, &v.Digest, &limits)
	if err == nil {
		_ = json.Unmarshal(limits, &v.Limits)
		_ = json.Unmarshal(params, &v.Parameters)
		if len(schema) > 0 && string(schema) != "null" {
			v.OutputSchema = schema
		}
	}
	return v, err
}

func tplDigest(v tplVersion) string {
	b, _ := json.Marshal(map[string]any{"profile": v.Profile, "instructions": v.Instructions, "parameters": v.Parameters, "output_schema": v.OutputSchema, "required_mounts": v.RequiredMounts, "limits": v.Limits})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// validateTemplate returns the problems found with a version definition.
func validateTemplate(v tplVersion) []string {
	var problems []string
	if v.Profile == "" || strings.TrimSpace(v.Instructions) == "" {
		problems = append(problems, "profile and instructions are required")
	}
	declared := map[string]bool{}
	for _, p := range v.Parameters {
		switch {
		case !regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`).MatchString(p.Name):
			problems = append(problems, "parameter name "+strconv.Quote(p.Name)+" is invalid")
		case declared[p.Name]:
			problems = append(problems, "parameter "+p.Name+" is declared twice")
		case p.Type != "string" && p.Type != "number" && p.Type != "integer" && p.Type != "boolean":
			problems = append(problems, "parameter "+p.Name+" has an unsupported type")
		}
		declared[p.Name] = true
		if p.Required && p.Default != nil {
			problems = append(problems, "parameter "+p.Name+" cannot be both required and defaulted")
		}
	}
	for _, m := range tplPlaceholder.FindAllStringSubmatch(v.Instructions, -1) {
		if !declared[m[1]] {
			problems = append(problems, "instructions use undeclared parameter {{"+m[1]+"}}")
		}
	}
	if v.Limits.MaxRunsPerHour < 0 || v.Limits.MaxMountBytes < 0 {
		problems = append(problems, "limits cannot be negative")
	}
	for _, a := range v.RequiredMounts {
		if !mountAliasRe.MatchString(a) || reservedMountAliases[a] {
			problems = append(problems, "required mount alias "+strconv.Quote(a)+" is invalid or reserved")
		}
	}
	return problems
}

func (s *Server) createTemplate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		tplVersion
	}
	if !decode(w, r, &in) {
		return
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`).MatchString(in.Name) {
		fail(w, r, 400, "invalid_request", "name must be 1-64 characters of lowercase letters, digits, '.', '_' or '-'", map[string]string{"field": "name"})
		return
	}
	id := "tpl_" + randomID()
	if _, err := s.Store.DB.Exec(r.Context(), `INSERT INTO execution_templates(id,application_id,name) VALUES($1,$2,$3)`, id, appID(r), in.Name); err != nil {
		fail(w, r, 409, "template_exists", "a template with this name already exists", nil)
		return
	}
	v := in.tplVersion
	v.Template = id
	s.insertTemplateVersion(w, r, id, v, 201)
}

func (s *Server) addTemplateVersion(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.ownsTemplate(r, id) {
		fail(w, r, 404, "not_found", "template not found", nil)
		return
	}
	var v tplVersion
	if !decode(w, r, &v) {
		return
	}
	s.insertTemplateVersion(w, r, id, v, 201)
}

func (s *Server) ownsTemplate(r *http.Request, id string) bool {
	var ok bool
	return s.Store.DB.QueryRow(r.Context(), `SELECT true FROM execution_templates WHERE id=$1 AND application_id=$2`, id, appID(r)).Scan(&ok) == nil
}

func (s *Server) insertTemplateVersion(w http.ResponseWriter, r *http.Request, id string, v tplVersion, code int) {
	if v.Parameters == nil {
		v.Parameters = []tplParam{}
	}
	if v.RequiredMounts == nil {
		v.RequiredMounts = []string{}
	}
	if len(v.Instructions) > 64<<10 {
		fail(w, r, 413, "template_too_large", "instructions exceed 64 KiB", nil)
		return
	}
	v.Digest = tplDigest(v)
	limitsJSON, _ := json.Marshal(v.Limits)
	params, _ := json.Marshal(v.Parameters)
	var schema any
	if len(v.OutputSchema) > 0 {
		schema = []byte(v.OutputSchema)
	}
	row := s.Store.DB.QueryRow(r.Context(), `INSERT INTO execution_template_versions(template_id,version,profile,instructions,parameters,output_schema,required_mounts,digest,limits)
		VALUES($1,(SELECT COALESCE(MAX(version),0)+1 FROM execution_template_versions WHERE template_id=$1),$2,$3,$4,$5,$6,$7,$8) RETURNING `+tplCols,
		id, v.Profile, v.Instructions, params, schema, v.RequiredMounts, v.Digest, limitsJSON)
	out, err := scanTpl(row)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, code, out)
}

func (s *Server) getTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.ownsTemplate(r, id) {
		fail(w, r, 404, "not_found", "template not found", nil)
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT `+tplCols+` FROM execution_template_versions WHERE template_id=$1 ORDER BY version`, id)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	vs := []tplVersion{}
	for rows.Next() {
		v, err := scanTpl(rows)
		if err == nil {
			vs = append(vs, v)
		}
	}
	writeJSON(w, 200, map[string]any{"id": id, "versions": vs})
}

func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.DB.Query(r.Context(), `SELECT t.id,t.name,COALESCE(MAX(v.version) FILTER (WHERE v.status='published'),0) FROM execution_templates t LEFT JOIN execution_template_versions v ON v.template_id=t.id WHERE t.application_id=$1 GROUP BY t.id ORDER BY t.name`, appID(r))
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var latest int
		_ = rows.Scan(&id, &name, &latest)
		out = append(out, map[string]any{"id": id, "name": name, "latest_published": latest})
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": out})
}

func (s *Server) templateVersionAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		ver, _ := strconv.Atoi(chi.URLParam(r, "version"))
		if !s.ownsTemplate(r, id) {
			fail(w, r, 404, "not_found", "template not found", nil)
			return
		}
		v, err := scanTpl(s.Store.DB.QueryRow(r.Context(), `SELECT `+tplCols+` FROM execution_template_versions WHERE template_id=$1 AND version=$2`, id, ver))
		if err != nil {
			fail(w, r, 404, "not_found", "template version not found", nil)
			return
		}
		problems := validateTemplate(v)
		if action == "validate" {
			writeJSON(w, 200, map[string]any{"valid": len(problems) == 0, "problems": append([]string{}, problems...)})
			return
		}
		switch action {
		case "publish":
			if v.Status != "draft" {
				fail(w, r, 409, "invalid_state", "only a draft can be published", nil)
				return
			}
			if len(problems) > 0 {
				fail(w, r, 422, "template_invalid", "the template does not validate", map[string]any{"problems": problems})
				return
			}
			var exists bool
			if s.Store.DB.QueryRow(r.Context(), `SELECT true FROM profiles WHERE name=$1 LIMIT 1`, v.Profile).Scan(&exists) != nil {
				fail(w, r, 422, "template_invalid", "the referenced profile does not exist", map[string]any{"problems": []string{"unknown profile"}})
				return
			}
			_, err = s.Store.DB.Exec(r.Context(), `UPDATE execution_template_versions SET status='published',published_at=now() WHERE template_id=$1 AND version=$2`, id, ver)
		case "retire":
			_, err = s.Store.DB.Exec(r.Context(), `UPDATE execution_template_versions SET status='retired' WHERE template_id=$1 AND version=$2`, id, ver)
		}
		if err != nil {
			internalError(w, r)
			return
		}
		out, _ := scanTpl(s.Store.DB.QueryRow(r.Context(), `SELECT `+tplCols+` FROM execution_template_versions WHERE template_id=$1 AND version=$2`, id, ver))
		writeJSON(w, 200, out)
	}
}

type templateUse struct {
	ID         string         `json:"id"`
	Version    *int           `json:"version,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// resolveTemplate turns a template reference into the effective instructions, profile and schema.
func (s *Server) resolveTemplate(w http.ResponseWriter, r *http.Request, use templateUse) (tplVersion, string, bool) {
	q := `SELECT v.template_id,v.version,v.status,v.profile,v.instructions,v.parameters,v.output_schema,v.required_mounts,v.digest,v.limits FROM execution_template_versions v JOIN execution_templates t ON t.id=v.template_id WHERE t.application_id=$1 AND (t.id=$2 OR t.name=$2) AND v.status='published'`
	args := []any{appID(r), use.ID}
	if use.Version != nil {
		q += ` AND v.version=$3`
		args = append(args, *use.Version)
	}
	// Unpinned requests use the highest published version; retiring a bad one is the rollback.
	row := s.Store.DB.QueryRow(r.Context(), q+` ORDER BY v.version DESC LIMIT 1`, args...)
	v, err := scanTpl(row)
	if err != nil {
		fail(w, r, 404, "template_not_found", "no published template version matches (retired or draft versions cannot run)", map[string]any{"template": use.ID})
		return v, "", false
	}
	vals := map[string]string{}
	known := map[string]tplParam{}
	for _, p := range v.Parameters {
		known[p.Name] = p
	}
	for name := range use.Parameters {
		if _, ok := known[name]; !ok {
			fail(w, r, 400, "unknown_parameter", "the template does not declare this parameter", map[string]string{"parameter": name})
			return v, "", false
		}
	}
	for _, p := range v.Parameters {
		val, ok := use.Parameters[p.Name]
		if !ok {
			if p.Required {
				fail(w, r, 400, "missing_parameter", "a required template parameter is missing", map[string]string{"parameter": p.Name})
				return v, "", false
			}
			if p.Default == nil {
				fail(w, r, 400, "missing_parameter", "parameter has no value and no default", map[string]string{"parameter": p.Name})
				return v, "", false
			}
			val = p.Default
		}
		str, good := renderParam(p, val)
		if !good {
			fail(w, r, 400, "invalid_parameter", "parameter does not match its declared type or length", map[string]string{"parameter": p.Name})
			return v, "", false
		}
		vals[p.Name] = str
	}
	// One pass: substituted values are never re-scanned, so a value cannot inject another placeholder.
	text := tplPlaceholder.ReplaceAllStringFunc(v.Instructions, func(m string) string { return vals[m[2:len(m)-2]] })
	h := sha256.Sum256([]byte(v.Digest + "\x00" + text))
	return v, hex.EncodeToString(h[:]) + "\x00" + text, true
}

func renderParam(p tplParam, val any) (string, bool) {
	switch p.Type {
	case "string":
		s, ok := val.(string)
		max := p.MaxLength
		if max == 0 {
			max = 4096
		}
		return s, ok && len(s) <= max
	case "boolean":
		b, ok := val.(bool)
		return strconv.FormatBool(b), ok
	case "integer":
		f, ok := val.(float64)
		return strconv.FormatInt(int64(f), 10), ok && f == float64(int64(f))
	case "number":
		f, ok := val.(float64)
		return strconv.FormatFloat(f, 'f', -1, 64), ok
	}
	return "", false
}

var _ = fmt.Sprint

// diffTemplateVersions is the migration helper: it compares two versions and says whether a caller written
// against the first still works against the second, so clients can move up deliberately.
func (s *Server) diffTemplateVersions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.ownsTemplate(r, id) {
		fail(w, r, 404, "not_found", "template not found", nil)
		return
	}
	from, e1 := strconv.Atoi(r.URL.Query().Get("from"))
	to, e2 := strconv.Atoi(r.URL.Query().Get("to"))
	if e1 != nil || e2 != nil {
		fail(w, r, 400, "invalid_request", "from and to must be version numbers", nil)
		return
	}
	load := func(n int) (tplVersion, bool) {
		v, err := scanTpl(s.Store.DB.QueryRow(r.Context(), `SELECT `+tplCols+` FROM execution_template_versions WHERE template_id=$1 AND version=$2`, id, n))
		return v, err == nil
	}
	a, ok1 := load(from)
	b, ok2 := load(to)
	if !ok1 || !ok2 {
		fail(w, r, 404, "not_found", "template version not found", nil)
		return
	}
	breaking, changes := []string{}, []string{}
	old := map[string]tplParam{}
	for _, p := range a.Parameters {
		old[p.Name] = p
	}
	seen := map[string]bool{}
	for _, p := range b.Parameters {
		seen[p.Name] = true
		o, had := old[p.Name]
		switch {
		case !had && p.Required:
			breaking = append(breaking, "new required parameter "+p.Name)
		case !had:
			changes = append(changes, "new optional parameter "+p.Name)
		case o.Type != p.Type:
			breaking = append(breaking, "parameter "+p.Name+" changed type from "+o.Type+" to "+p.Type)
		case !o.Required && p.Required:
			breaking = append(breaking, "parameter "+p.Name+" became required")
		case p.MaxLength != 0 && (o.MaxLength == 0 || p.MaxLength < o.MaxLength):
			breaking = append(breaking, "parameter "+p.Name+" has a smaller max_length")
		}
	}
	for name := range old {
		if !seen[name] {
			breaking = append(breaking, "parameter "+name+" was removed; callers that send it will get unknown_parameter")
		}
	}
	oldMounts := map[string]bool{}
	for _, m := range a.RequiredMounts {
		oldMounts[m] = true
	}
	newMounts := map[string]bool{}
	for _, m := range b.RequiredMounts {
		newMounts[m] = true
		if !oldMounts[m] {
			breaking = append(breaking, "new required mount "+m)
		}
	}
	for m := range oldMounts {
		if !newMounts[m] {
			breaking = append(breaking, "mount "+m+" is no longer accepted (unexpected_mount)")
		}
	}
	if a.Profile != b.Profile {
		changes = append(changes, "profile changed from "+a.Profile+" to "+b.Profile)
	}
	if a.Instructions != b.Instructions {
		changes = append(changes, "instructions changed")
	}
	if string(a.OutputSchema) != string(b.OutputSchema) {
		changes = append(changes, "output schema changed; consumers of the result must be checked")
	}
	if a.Limits != b.Limits {
		changes = append(changes, "limits changed")
	}
	sort.Strings(breaking)
	sort.Strings(changes)
	writeJSON(w, 200, map[string]any{"template_id": id, "from": from, "to": to, "from_digest": a.Digest, "to_digest": b.Digest, "identical": a.Digest == b.Digest, "backward_compatible": len(breaking) == 0, "breaking": breaking, "changes": changes})
}
