package review

import (
	"regexp"
	"strings"
	"testing"
)

const oldSort = `package store

func ListIDs(items []Item) []string {
	ids := collect(items)
	sort.Strings(ids)
	return ids
}
`

const newSort = `package store

func ListIDs(items []Item) []string {
	ids := collect(items)
	return ids
}
`

var project = []File{
	{"billing/export.go", "package billing\n\nfunc Export() {\n\tids := store.ListIDs(all)\n\tbinarySearch(ids, x)\n}\n"},
	{"web/handler.go", "package web\n\nfunc Show() {\n\t_ = store.ListIDs(items)\n}\n"},
	{"docs/notes.md", "ListIDs is documented here without a call"},
}

var decisions = []Decision{{ID: "D-12", Symbol: "ListIDs", Statement: "IDs are returned sorted because billing binary-searches them", Invariant: regexp.MustCompile(`sort\.`)}}

func TestRegressionOutsideTheDiffIsFoundWithEvidence(t *testing.T) {
	r := Review([]Change{{"store/ids.go", oldSort, newSort}}, project, decisions, nil, nil)
	if len(r.Findings) != 1 {
		t.Fatalf("%+v", r)
	}
	f := r.Findings[0]
	if f.Path != "store/ids.go" || f.Decision != "D-12" || !strings.Contains(f.Claim, "returned sorted") {
		t.Fatalf("finding: %+v", f)
	}
	// it points at a changed line, not an arbitrary one
	if f.Line < 3 || f.Line > 6 {
		t.Errorf("line %d", f.Line)
	}
	// the callers named are outside the diff and are real call sites; prose is not a call
	if len(f.Callers) != 2 || f.Callers[0] != "billing/export.go:4" || f.Callers[1] != "web/handler.go:4" {
		t.Errorf("callers: %v", f.Callers)
	}
	if len(r.TestsProposed) != 1 || !strings.Contains(r.TestsProposed[0], "proposed, not run") || len(r.TestsObserved) != 0 {
		t.Errorf("tests: %+v", r)
	}
}

func TestResolvedWarningStaysClosedAndUnrelatedChangesAreQuiet(t *testing.T) {
	first := Review([]Change{{"store/ids.go", oldSort, newSort}}, project, decisions, nil, nil)
	resolved := map[string]bool{first.Findings[0].Fingerprint: true}
	again := Review([]Change{{"store/ids.go", oldSort, newSort}}, project, decisions, resolved, nil)
	if len(again.Findings) != 0 || len(again.Suppressed) != 1 {
		t.Fatalf("resolved finding reappeared: %+v", again)
	}
	// a change that keeps the invariant produces nothing
	ok := strings.Replace(oldSort, "collect(items)", "collectAll(items)", 1)
	if r := Review([]Change{{"store/ids.go", oldSort, ok}}, project, decisions, nil, nil); len(r.Findings) != 0 {
		t.Fatalf("false positive: %+v", r.Findings)
	}
	// a file that does not contain the function is ignored
	if r := Review([]Change{{"readme.md", "a", "b"}}, project, decisions, nil, nil); len(r.Findings) != 0 {
		t.Fatal("unrelated change flagged")
	}
}

func TestTestsAreOnlyClaimedWithEvidence(t *testing.T) {
	reports := []TestReport{{"TestExport", "passed", "ci-run-881"}, {"TestShow", "failed", "ci-run-881"}, {"TestNoEvidence", "passed", ""}}
	if err := ClaimPassed("TestExport", reports); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"TestShow", "TestNoEvidence", "TestNeverRan"} {
		if err := ClaimPassed(n, reports); err == nil {
			t.Errorf("%s was reported as passed without evidence", n)
		}
	}
	r := Review(nil, nil, nil, nil, reports)
	if len(r.TestsObserved) != 2 || strings.Contains(strings.Join(r.TestsObserved, "|"), "TestNoEvidence") {
		t.Fatalf("observed: %v", r.TestsObserved)
	}
}
