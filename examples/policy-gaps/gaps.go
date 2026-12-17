// Package gaps is a consumer-side example for #56: compare policy revisions with a folder of evidence
// and produce a gap register. Requirements carry clause anchors and effective dates; each gets a
// disposition (supported, contradicted, missing_evidence, superseded); a revision invalidates only the
// rows whose clause changed. Decisions that need a person are listed, not made.
package gaps

import "sort"

type Clause struct {
	ID        string // stable clause anchor, e.g. "4.2"
	Text      string
	Effective string // YYYY-MM-DD
	Replaces  string // clause ID in the previous revision this one supersedes
}

type Policy struct {
	Revision string
	Clauses  []Clause
}

type Evidence struct {
	ID        string
	Clause    string
	Stance    string // supports | contradicts
	Available bool   // false when the attachment the record refers to is missing
}

type Row struct {
	Clause      string   `json:"clause"`
	Disposition string   `json:"disposition"`
	Evidence    []string `json:"evidence"`
	NeedsPerson bool     `json:"needs_decision"`
	Revision    string   `json:"built_from_revision"`
}

type Register struct {
	Rows    []Row `json:"rows"`
	Rebuilt int   `json:"rows_rebuilt"`
}

func rowFor(c Clause, rev string, ev []Evidence, superseded map[string]bool) Row {
	r := Row{Clause: c.ID, Evidence: []string{}, Revision: rev}
	if superseded[c.ID] {
		r.Disposition = "superseded"
		return r
	}
	sup, con, missing := 0, 0, 0
	for _, e := range ev {
		if e.Clause != c.ID {
			continue
		}
		r.Evidence = append(r.Evidence, e.ID)
		switch {
		case !e.Available:
			missing++
		case e.Stance == "contradicts":
			con++
		default:
			sup++
		}
	}
	switch {
	case con > 0:
		r.Disposition, r.NeedsPerson = "contradicted", true
	case sup == 0 && missing > 0:
		r.Disposition, r.NeedsPerson = "missing_evidence", true
	case sup == 0:
		r.Disposition, r.NeedsPerson = "missing_evidence", true
	default:
		r.Disposition = "supported"
	}
	sort.Strings(r.Evidence)
	return r
}

// Build creates the register for the newest revision. oldReg may be nil. Rows are rebuilt only when
// their clause text/effective date changed, they gained or lost a replacement, or their evidence changed.
func Build(old Policy, oldReg *Register, cur Policy, ev []Evidence) Register {
	superseded := map[string]bool{}
	for _, c := range cur.Clauses {
		if c.Replaces != "" {
			superseded[c.Replaces] = true
		}
	}
	prevClause := map[string]Clause{}
	for _, c := range old.Clauses {
		prevClause[c.ID] = c
	}
	prevRow := map[string]Row{}
	if oldReg != nil {
		for _, r := range oldReg.Rows {
			prevRow[r.Clause] = r
		}
	}
	reg := Register{}
	all := append([]Clause(nil), cur.Clauses...)
	// clauses that were replaced still appear, marked superseded, so the register shows the history
	for _, c := range old.Clauses {
		if superseded[c.ID] {
			all = append(all, c)
		}
	}
	for _, c := range all {
		want := rowFor(c, cur.Revision, ev, superseded)
		if p, ok := prevRow[c.ID]; ok && prevClause[c.ID] == c && p.Disposition == want.Disposition && equal(p.Evidence, want.Evidence) {
			reg.Rows = append(reg.Rows, p) // unchanged: keep the earlier row and its revision
			continue
		}
		reg.Rows = append(reg.Rows, want)
		reg.Rebuilt++
	}
	sort.Slice(reg.Rows, func(i, j int) bool { return reg.Rows[i].Clause < reg.Rows[j].Clause })
	return reg
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Decisions lists what a person must resolve.
func (r Register) Decisions() []string {
	var out []string
	for _, row := range r.Rows {
		if row.NeedsPerson {
			out = append(out, row.Clause+": "+row.Disposition)
		}
	}
	return out
}
