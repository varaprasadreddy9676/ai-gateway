// Package validator is a consumer-side example for fresh, snapshot-based tasks: a manifest of authorized
// sources (opaque IDs, revision, digest, scope, expiry), a validator that checks each claim's pointer
// against the canonical text, and a dependency check that says which derived summaries must be rebuilt.
// It uses only synthetic fixtures and makes no model calls. File contents are treated as evidence, never
// as instructions, and nothing here writes outside its own output.
package validator

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Source struct {
	ID        string    `json:"id"`     // opaque to the model; the path never appears in claims
	Path      string    `json:"path"`   // relative to the fixture root
	Scope     string    `json:"scope"`  // tenant that authorized it
	Revision  int       `json:"revision"`
	Digest    string    `json:"digest"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Manifest struct {
	Scope   string   `json:"scope"`
	Sources []Source `json:"sources"`
}

type Claim struct {
	Text    string `json:"text"`
	Source  string `json:"source"`
	Start   int    `json:"line_start"`
	End     int    `json:"line_end"`
	Excerpt string `json:"excerpt"`
}

type Verdict struct {
	Claim  string `json:"claim"`
	Status string `json:"status"` // verified | unsupported | stale | revoked | expired | out_of_scope | fabricated_anchor
	Reason string `json:"reason,omitempty"`
}

type Summary struct {
	ID        string            `json:"id"`
	DependsOn map[string]string `json:"depends_on"` // source id -> digest it was built from
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Build records a manifest for the given relative paths under root.
func Build(root, scope string, paths []string, expires time.Time) (Manifest, error) {
	m := Manifest{Scope: scope}
	sort.Strings(paths)
	for i, p := range paths {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return m, err
		}
		m.Sources = append(m.Sources, Source{ID: "src_" + digest([]byte(scope + "/" + p))[:10], Path: p, Scope: scope, Revision: 1 + 0*i, Digest: digest(b), ExpiresAt: expires})
	}
	return m, nil
}

// Validate checks every claim. revoked lists source IDs whose access has been withdrawn.
func Validate(root string, m Manifest, claims []Claim, revoked map[string]bool, now time.Time) []Verdict {
	byID := map[string]Source{}
	for _, s := range m.Sources {
		byID[s.ID] = s
	}
	out := make([]Verdict, 0, len(claims))
	for _, c := range claims {
		v := Verdict{Claim: c.Text}
		s, ok := byID[c.Source]
		switch {
		case !ok:
			v.Status, v.Reason = "out_of_scope", "source is not part of this snapshot's authorized manifest"
		case s.Scope != m.Scope:
			v.Status, v.Reason = "out_of_scope", "source belongs to another scope"
		case revoked[s.ID]:
			v.Status, v.Reason = "revoked", "access to this source was withdrawn"
		case !s.ExpiresAt.IsZero() && now.After(s.ExpiresAt):
			v.Status, v.Reason = "expired", "the grant for this source has expired"
		default:
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.Path)))
			if err != nil {
				v.Status, v.Reason = "stale", "the source is no longer readable"
			} else if digest(b) != s.Digest {
				v.Status, v.Reason = "stale", "the source changed after the snapshot was taken"
			} else {
				lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
				switch {
				case c.Start < 1 || c.End < c.Start || c.End > len(lines):
					v.Status, v.Reason = "fabricated_anchor", "the cited lines do not exist"
				case c.Excerpt == "":
					v.Status, v.Reason = "unsupported", "no excerpt was given to check"
				case !strings.Contains(strings.Join(lines[c.Start-1:c.End], "\n"), c.Excerpt):
					v.Status, v.Reason = "unsupported", "the excerpt is not in the cited lines"
				default:
					v.Status = "verified"
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// Rebuild returns the summaries that depended on a source that changed, was revoked or expired. They
// must be regenerated (or dropped) before the next run uses them.
func Rebuild(root string, m Manifest, summaries []Summary, revoked map[string]bool, now time.Time) []string {
	byID := map[string]Source{}
	for _, s := range m.Sources {
		byID[s.ID] = s
	}
	var out []string
	for _, sm := range summaries {
		for id, d := range sm.DependsOn {
			s, ok := byID[id]
			bad := !ok || revoked[id] || (!s.ExpiresAt.IsZero() && now.After(s.ExpiresAt))
			if !bad {
				if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.Path))); err != nil || digest(b) != d {
					bad = true
				}
			}
			if bad {
				out = append(out, sm.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
