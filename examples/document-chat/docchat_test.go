package docchat

import (
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
)

func contract() Doc {
	return Doc{"contract.pdf", docadapt.BuildPDF([]string{"Setup fee 100.00 effective 2026-01-01", "Payment due in 30 days"})}
}
func amendment(fee string) Doc {
	return Doc{"amendment.pdf", docadapt.BuildPDF([]string{"Amendment 1: setup fee " + fee + " effective 2026-03-01", ""})} // page 2 has no text layer
}
func prices(v any) Doc {
	return Doc{"prices.xlsx", docadapt.BuildXLSX([]string{"Fees"}, map[string][][]any{"Fees": {{"item", "fee"}, {"setup", v}}})}
}

func index(t *testing.T, s *Store, docs ...Doc) []*Index {
	t.Helper()
	var out []*Index
	for _, d := range docs {
		ix, err := s.Index(d)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ix)
	}
	return out
}

func TestControllingAmendmentAndMatchingCellAreCited(t *testing.T) {
	s := NewStore()
	ixs := index(t, s, contract(), amendment("120.00"), prices("120.00"))
	a, err := FeeOnDate(ixs, "2026-03-15", "setup")
	if err != nil {
		t.Fatal(err)
	}
	if a.FeeCents != 12000 || a.Controlling.String() != "amendment.pdf p.1" || a.Corroborated == nil || a.Corroborated.String() != "prices.xlsx Fees!B2" || len(a.Conflicts) != 0 {
		t.Fatalf("%+v", a)
	}
	// before the amendment the contract fee applies
	if b, _ := FeeOnDate(ixs, "2026-02-01", "setup"); b.FeeCents != 10000 || b.Controlling.Doc != "contract.pdf" {
		t.Fatalf("early date: %+v", b)
	}
	// the unreadable page is named, not silently ignored
	if len(a.Unreadable) != 1 || !strings.Contains(a.Unreadable[0], "amendment.pdf p.2") {
		t.Fatalf("unreadable: %v", a.Unreadable)
	}
	// no statement applies yet: refuse instead of guessing
	if _, err := FeeOnDate(ixs, "2025-12-31", "setup"); err == nil {
		t.Fatal("answered for a date before any fee took effect")
	}
}

func TestSheetDisagreementIsAConflictAndChangesReindexOnlyThatDocument(t *testing.T) {
	s := NewStore()
	ixs := index(t, s, contract(), amendment("120.00"), prices("125.00"))
	a, _ := FeeOnDate(ixs, "2026-03-15", "setup")
	if len(a.Conflicts) != 1 || a.Corroborated != nil || !strings.Contains(a.Conflicts[0], "prices.xlsx Fees!B2 says 125.00") {
		t.Fatalf("conflict not reported: %+v", a)
	}
	if s.Extractions != 3 {
		t.Fatalf("first pass extractions: %d", s.Extractions)
	}
	// the same revisions again: nothing is extracted twice
	index(t, s, contract(), amendment("120.00"), prices("125.00"))
	if s.Extractions != 3 {
		t.Fatalf("unchanged documents were re-extracted: %d", s.Extractions)
	}
	// changing the price sheet re-extracts only that file
	ixs = index(t, s, contract(), amendment("120.00"), prices("120.00"))
	if s.Extractions != 4 {
		t.Fatalf("one changed document should cost one extraction: %d", s.Extractions)
	}
	if a, _ := FeeOnDate(ixs, "2026-03-15", "setup"); a.Corroborated == nil || len(a.Conflicts) != 0 {
		t.Fatalf("after the fix: %+v", a)
	}
}

func TestRelevantReadsTheMinimumSections(t *testing.T) {
	s := NewStore()
	ixs := index(t, s, contract(), amendment("120.00"), prices("120.00"))
	got := Relevant(ixs, "payment", "30 days")
	if len(got) != 1 || got[0].Ref.String() != "contract.pdf p.2" {
		t.Fatalf("%+v", got)
	}
}
