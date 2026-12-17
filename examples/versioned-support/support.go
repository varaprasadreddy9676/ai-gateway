// Package support is a consumer-side example for #52: answer product support questions from versioned
// manuals and resolved cases. Entries are indexed by product version, role and feature; published
// guidance outranks anecdotal cases; every answer cites version and section; and a question the corpus
// cannot support is escalated with the facts that are missing rather than answered from a nearby version.
package support

import (
	"sort"
	"strings"
)

type Kind string

const (
	Published Kind = "published"
	Case      Kind = "case" // sanitized resolved ticket
)

type Entry struct {
	Kind    Kind
	Version string // "2.1"
	Role    string // minimum role allowed to see it: viewer < editor < admin
	Feature string
	Section string
	Text    string
}

var roleRank = map[string]int{"viewer": 1, "editor": 2, "admin": 3}

type Question struct {
	Version string
	Role    string
	Feature string
	Text    string
}

type Citation struct {
	Version string `json:"version"`
	Section string `json:"section"`
	Kind    Kind   `json:"kind"`
}
type Answer struct {
	Text      string     `json:"text"`
	Citations []Citation `json:"citations"`
	Escalate  bool       `json:"escalate"`
	Missing   []string   `json:"missing_facts,omitempty"`
}

func terms(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(strings.ToLower(s)) {
		if len(w) > 3 {
			out[strings.Trim(w, ".,?!")] = true
		}
	}
	return out
}

func score(e Entry, q map[string]bool) int {
	n := 0
	for w := range terms(e.Text + " " + e.Feature) {
		if q[w] {
			n++
		}
	}
	return n
}

// Answer filters by exact version, role permission and feature before ranking, so a nearby version's
// instructions can never be returned.
func Answer_(corpus []Entry, q Question) Answer {
	var missing []string
	if q.Version == "" {
		missing = append(missing, "product version")
	}
	if q.Role == "" {
		missing = append(missing, "user role")
	}
	if q.Feature == "" {
		missing = append(missing, "feature")
	}
	if len(missing) > 0 {
		return Answer{Escalate: true, Missing: missing}
	}
	qt := terms(q.Text)
	var hits []Entry
	for _, e := range corpus {
		if e.Version != q.Version || e.Feature != q.Feature || roleRank[q.Role] < roleRank[e.Role] || score(e, qt) == 0 {
			continue
		}
		hits = append(hits, e)
	}
	if len(hits) == 0 {
		return Answer{Escalate: true, Missing: []string{"no guidance for version " + q.Version + ", feature " + q.Feature + " visible to role " + q.Role}}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Kind != hits[j].Kind {
			return hits[i].Kind == Published // published guidance first
		}
		return score(hits[i], qt) > score(hits[j], qt)
	})
	best := hits[0]
	a := Answer{Text: best.Text, Citations: []Citation{{best.Version, best.Section, best.Kind}}}
	if best.Kind == Case {
		a.Text = "Unpublished workaround from a resolved case (not official guidance): " + best.Text
	}
	return a
}

// Baseline is the comparison arm: keyword retrieval that ignores version and role, as an existing
// search box might. It exists to show what the filtered version prevents.
func Baseline(corpus []Entry, text string) *Entry {
	qt := terms(text)
	var best *Entry
	bs := 0
	for i := range corpus {
		if s := score(corpus[i], qt); s > bs {
			bs, best = s, &corpus[i]
		}
	}
	return best
}
