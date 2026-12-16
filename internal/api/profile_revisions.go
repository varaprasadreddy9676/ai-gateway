package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

// recordProfileRevision appends an immutable snapshot of the profile as it is now. It runs inside
// the same transaction as the change, so a revision exists exactly when the change committed.
func (s *Server) recordProfileRevision(ctx context.Context, r *http.Request, profileID, summary string) (int, error) {
	var rev int
	err := s.Store.Conn(ctx).QueryRow(ctx, `INSERT INTO profile_revisions(profile_id,revision,snapshot,actor,summary)
		SELECT p.id, COALESCE((SELECT max(revision) FROM profile_revisions WHERE profile_id=p.id),0)+1,
		       to_jsonb(p) || jsonb_build_object('targets', COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY t.position) FROM profile_targets t WHERE t.profile_id=p.id),'[]'::jsonb)),
		       $2, $3
		  FROM profiles p WHERE p.id=$1 RETURNING revision`, profileID, srvActor(s, r), summary).Scan(&rev)
	return rev, err
}

func srvActor(s *Server, r *http.Request) string { return s.actorName(r) }

func (s *Server) listProfileRevisions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.DB.Query(r.Context(), `SELECT revision,actor,summary,created_at FROM profile_revisions WHERE profile_id=$1 ORDER BY revision DESC`, chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var rev int
		var actor, summary string
		var at any
		if rows.Scan(&rev, &actor, &summary, &at) != nil {
			internalError(w, r)
			return
		}
		out = append(out, map[string]any{"revision": rev, "actor": actor, "summary": summary, "created_at": at})
	}
	writeJSON(w, 200, out)
}

func (s *Server) loadRevision(ctx context.Context, profileID string, rev int) (store.Profile, json.RawMessage, error) {
	var raw []byte
	if err := s.Store.DB.QueryRow(ctx, `SELECT snapshot FROM profile_revisions WHERE profile_id=$1 AND revision=$2`, profileID, rev).Scan(&raw); err != nil {
		return store.Profile{}, nil, err
	}
	var p store.Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return store.Profile{}, nil, err
	}
	return p, raw, nil
}

func (s *Server) getProfileRevision(w http.ResponseWriter, r *http.Request) {
	rev, _ := strconv.Atoi(chi.URLParam(r, "rev"))
	_, raw, err := s.loadRevision(r.Context(), chi.URLParam(r, "id"), rev)
	if err != nil {
		fail(w, r, 404, "not_found", "revision not found", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

// rollbackProfile restores an earlier revision as a NEW revision, so history stays append-only and
// the rollback itself is traceable. Routing for new requests follows the restored profile at once;
// requests already executing keep the targets they were routed to.
func (s *Server) rollbackProfile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in struct {
		Revision int    `json:"revision"`
		Summary  string `json:"summary"`
	}
	if !decode(w, r, &in) {
		return
	}
	target, _, err := s.loadRevision(r.Context(), id, in.Revision)
	if err != nil {
		fail(w, r, 404, "not_found", "revision not found", nil)
		return
	}
	target.ID = id
	newRev := 0
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		_, beforeSnap := s.loadProfileSnapshot(txCtx, id)
		if err := profiles.Save(txCtx, s.Store, target, false); err != nil {
			return err
		}
		summary := fmt.Sprintf("Rolled back to revision %d", in.Revision)
		if in.Summary != "" {
			summary += ": " + in.Summary
		}
		if newRev, err = s.recordProfileRevision(txCtx, r, id, summary); err != nil {
			return err
		}
		_, afterSnap := s.loadProfileSnapshot(txCtx, id)
		return s.writeAuditTx(txCtx, r, audit.Entry{Action: "profile.rollback", ResourceType: "profile", ResourceID: id, Summary: summary, Before: beforeSnap, After: afterSnap})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		profileError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"profile_id": id, "restored_revision": in.Revision, "new_revision": newRev})
}

type compareScenario struct {
	Name                 string   `json:"name"`
	RequiredCapabilities []string `json:"required_capabilities"`
	Mode                 string   `json:"mode"` // "model" or "agent": the class of engine the scenario is allowed to use
}

// pickTarget evaluates a revision's targets statically against a scenario: first target whose engine
// class is allowed by the profile routing mode and whose capability matrix covers the requirements.
func pickTarget(p store.Profile, sc compareScenario) map[string]any {
	for i, t := range p.Targets {
		model := engines.IsModel(t.Engine)
		if sc.Mode == "model" && !model || sc.Mode == "agent" && model {
			continue
		}
		if !router.ModeAllowed(model, p.RoutingMode, "any") {
			return map[string]any{"result": "policy_denied"}
		}
		if len(engines.MissingCapabilities(engines.EffectiveCapabilities(t.Engine, nil), sc.RequiredCapabilities)) > 0 {
			continue
		}
		return map[string]any{"result": "routed", "target_position": i, "engine": t.Engine, "model": t.Model}
	}
	return map[string]any{"result": "no_target"}
}

// compareProfileRevisions is a dry run: it changes nothing, calls no provider and sends no user
// payload. It diffs two revisions and shows which target each synthetic scenario would use under each.
func (s *Server) compareProfileRevisions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in struct {
		From      int               `json:"from"`
		To        int               `json:"to"`
		Scenarios []compareScenario `json:"scenarios"`
	}
	if !decode(w, r, &in) {
		return
	}
	a, rawA, errA := s.loadRevision(r.Context(), id, in.From)
	b, rawB, errB := s.loadRevision(r.Context(), id, in.To)
	if errA != nil || errB != nil {
		fail(w, r, 404, "not_found", "revision not found", nil)
		return
	}
	var ma, mb map[string]any
	_ = json.Unmarshal(rawA, &ma)
	_ = json.Unmarshal(rawB, &mb)
	changed := []string{}
	for _, k := range sortedKeys(ma, mb) {
		ja, _ := json.Marshal(ma[k])
		jb, _ := json.Marshal(mb[k])
		if string(ja) != string(jb) {
			changed = append(changed, k)
		}
	}
	scenarios := []map[string]any{}
	for _, sc := range in.Scenarios {
		from, to := pickTarget(a, sc), pickTarget(b, sc)
		fj, _ := json.Marshal(from)
		tj, _ := json.Marshal(to)
		scenarios = append(scenarios, map[string]any{"name": sc.Name, "from": from, "to": to, "changed": string(fj) != string(tj)})
	}
	writeJSON(w, 200, map[string]any{"from": in.From, "to": in.To, "changed_fields": changed, "scenarios": scenarios, "dry_run": true})
}

func sortedKeys(maps ...map[string]any) []string {
	seen := map[string]bool{}
	var keys []string
	for _, m := range maps {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
