package support

import (
	"strings"
	"testing"
)

var corpus = []Entry{
	{Published, "2.0", "viewer", "export", "3.1 Exporting", "Open the File menu and choose Export report to download a CSV."},
	{Published, "3.0", "viewer", "export", "5.2 Exporting", "Open the Share panel and choose Export report to download a CSV."},
	{Published, "3.0", "admin", "export", "5.9 Bulk export", "Admins can export every workspace report from the Admin console."},
	{Case, "3.0", "viewer", "export", "case-4417", "Customer fixed a stuck export report by clearing the browser cache."},
	{Case, "3.0", "viewer", "billing", "case-5120", "Invoice report downloads need the billing contact set."},
}

func TestIdenticalQuestionGetsTheRightVersionAndCitesIt(t *testing.T) {
	q := Question{Version: "2.0", Role: "viewer", Feature: "export", Text: "How do I export a report?"}
	a2 := Answer_(corpus, q)
	q.Version = "3.0"
	a3 := Answer_(corpus, q)
	if !strings.Contains(a2.Text, "File menu") || a2.Citations[0].Version != "2.0" || a2.Citations[0].Section != "3.1 Exporting" {
		t.Fatalf("2.0: %+v", a2)
	}
	if !strings.Contains(a3.Text, "Share panel") || a3.Citations[0].Version != "3.0" || a3.Citations[0].Kind != Published {
		t.Fatalf("3.0: %+v", a3)
	}
	// the version-blind comparison arm can return the other version's menu path
	if b := Baseline(corpus, "How do I export a report? File menu"); b == nil || b.Version != "2.0" {
		t.Fatalf("baseline arm: %+v", b)
	}
}

func TestPermissionsAndPublishedOverCases(t *testing.T) {
	viewer := Answer_(corpus, Question{Version: "3.0", Role: "viewer", Feature: "export", Text: "export every workspace report"})
	for _, c := range viewer.Citations {
		if c.Section == "5.9 Bulk export" {
			t.Fatal("an admin-only section was shown to a viewer")
		}
	}
	admin := Answer_(corpus, Question{Version: "3.0", Role: "admin", Feature: "export", Text: "export every workspace report"})
	if admin.Citations[0].Section != "5.9 Bulk export" {
		t.Fatalf("admin: %+v", admin)
	}
	// published guidance beats an anecdote even if the anecdote scores higher
	got := Answer_(corpus, Question{Version: "3.0", Role: "viewer", Feature: "export", Text: "export stuck report browser cache"})
	if got.Citations[0].Kind != Published {
		t.Fatalf("a case outranked published guidance: %+v", got)
	}
	// a case is labelled as unofficial when it is all there is
	only := Answer_([]Entry{corpus[3]}, Question{Version: "3.0", Role: "viewer", Feature: "export", Text: "stuck export"})
	if !strings.HasPrefix(only.Text, "Unpublished workaround") || only.Citations[0].Kind != Case {
		t.Fatalf("case labelling: %+v", only)
	}
}

func TestUnsupportedQuestionsEscalateWithMissingFacts(t *testing.T) {
	a := Answer_(corpus, Question{Role: "viewer", Text: "how do I export?"})
	if !a.Escalate || len(a.Missing) != 2 || a.Missing[0] != "product version" || a.Missing[1] != "feature" {
		t.Fatalf("missing facts: %+v", a)
	}
	// a version with no guidance is not answered from a neighbouring version
	b := Answer_(corpus, Question{Version: "2.5", Role: "viewer", Feature: "export", Text: "export report"})
	if !b.Escalate || len(b.Citations) != 0 || !strings.Contains(b.Missing[0], "2.5") {
		t.Fatalf("neighbouring version leaked: %+v", b)
	}
}
