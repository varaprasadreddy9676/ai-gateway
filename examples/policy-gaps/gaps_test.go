package gaps

import (
	"reflect"
	"testing"
)

var rev1 = Policy{Revision: "r1", Clauses: []Clause{
	{ID: "3.1", Text: "Access reviews quarterly", Effective: "2025-01-01"},
	{ID: "4.2", Text: "Backups retained 30 days", Effective: "2025-01-01"},
	{ID: "5.1", Text: "Vendors assessed annually", Effective: "2025-01-01"},
	{ID: "6.3", Text: "Laptops encrypted", Effective: "2025-01-01"},
}}

var evidence = []Evidence{
	{"ev-access-q1", "3.1", "supports", true},
	{"ev-backup-log", "4.2", "supports", true},
	{"ev-vendor-sheet", "5.1", "supports", false}, // attachment missing
	{"ev-laptop-scan", "6.3", "supports", true},
	{"ev-laptop-incident", "6.3", "contradicts", true},
}

func byClause(r Register) map[string]Row {
	m := map[string]Row{}
	for _, row := range r.Rows {
		m[row.Clause] = row
	}
	return m
}

func TestSupersededMissingAndContradictoryAreDistinct(t *testing.T) {
	rev2 := Policy{Revision: "r2", Clauses: []Clause{
		{ID: "3.1", Text: "Access reviews quarterly", Effective: "2025-01-01"},
		{ID: "4.3", Text: "Backups retained 90 days", Effective: "2026-01-01", Replaces: "4.2"},
		{ID: "5.1", Text: "Vendors assessed annually", Effective: "2025-01-01"},
		{ID: "6.3", Text: "Laptops encrypted", Effective: "2025-01-01"},
	}}
	reg := Build(rev1, nil, rev2, evidence)
	m := byClause(reg)
	if m["4.2"].Disposition != "superseded" || m["5.1"].Disposition != "missing_evidence" || m["6.3"].Disposition != "contradicted" || m["3.1"].Disposition != "supported" {
		t.Fatalf("%+v", m)
	}
	if m["4.3"].Disposition != "missing_evidence" {
		t.Errorf("the replacement clause has no evidence yet: %+v", m["4.3"])
	}
	if !reflect.DeepEqual(reg.Decisions(), []string{"4.3: missing_evidence", "5.1: missing_evidence", "6.3: contradicted"}) {
		t.Errorf("decisions: %v", reg.Decisions())
	}
	if m["4.2"].NeedsPerson {
		t.Error("a superseded clause needs no decision")
	}
}

func TestRevisingOneClauseRebuildsOnlyAffectedRows(t *testing.T) {
	first := Build(Policy{}, nil, rev1, evidence)
	if first.Rebuilt != 4 {
		t.Fatalf("first build: %d", first.Rebuilt)
	}
	// identical inputs: nothing is rebuilt
	if again := Build(rev1, &first, rev1, evidence); again.Rebuilt != 0 || !reflect.DeepEqual(again.Rows, first.Rows) {
		t.Fatalf("no-op rebuilt %d rows", again.Rebuilt)
	}
	// one clause's text changes
	rev1b := Policy{Revision: "r1b", Clauses: append([]Clause(nil), rev1.Clauses...)}
	rev1b.Clauses[2].Text = "Vendors assessed every six months"
	second := Build(rev1, &first, rev1b, evidence)
	if second.Rebuilt != 1 {
		t.Fatalf("one revised clause rebuilt %d rows", second.Rebuilt)
	}
	for _, r := range second.Rows {
		if r.Clause != "5.1" && r.Revision != "r1" {
			t.Errorf("row %s was needlessly rebuilt (revision %s)", r.Clause, r.Revision)
		}
		if r.Clause == "5.1" && r.Revision != "r1b" {
			t.Errorf("revised row kept a stale revision: %+v", r)
		}
	}
	// new evidence for one clause rebuilds that row only
	more := append(append([]Evidence(nil), evidence...), Evidence{"ev-vendor-signed", "5.1", "supports", true})
	third := Build(rev1b, &second, rev1b, more)
	if third.Rebuilt != 1 || byClause(third)["5.1"].Disposition != "supported" {
		t.Fatalf("evidence change: %d %+v", third.Rebuilt, byClause(third)["5.1"])
	}
}
