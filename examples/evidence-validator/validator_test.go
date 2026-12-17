package validator

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixtures(t *testing.T) (root string, m Manifest) {
	t.Helper()
	root = t.TempDir()
	if err := os.CopyFS(root, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	m, err := Build(root, "tenant-a", []string{"tenant-a/contract.txt", "tenant-a/notes.txt"}, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return root, m
}

func id(m Manifest, path string) string {
	for _, s := range m.Sources {
		if s.Path == path {
			return s.ID
		}
	}
	return "missing"
}

func TestClaimsAreCheckedAgainstCanonicalText(t *testing.T) {
	root, m := fixtures(t)
	c := id(m, "tenant-a/contract.txt")
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	got := Validate(root, m, []Claim{
		{Text: "fee is 120", Source: c, Start: 3, End: 3, Excerpt: "setup fee is 120 USD"},
		{Text: "fee is 130", Source: c, Start: 3, End: 3, Excerpt: "setup fee is 130 USD"},
		{Text: "fabricated line", Source: c, Start: 40, End: 41, Excerpt: "anything"},
		{Text: "no excerpt", Source: c, Start: 1, End: 1},
		{Text: "other tenant", Source: "src_tenant_b", Start: 1, End: 1, Excerpt: "confidential"},
	}, nil, now)
	want := []string{"verified", "unsupported", "fabricated_anchor", "unsupported", "out_of_scope"}
	for i, w := range want {
		if got[i].Status != w {
			t.Errorf("claim %d: %s (%s), want %s", i, got[i].Status, got[i].Reason, w)
		}
	}
}

// A changed or revoked document invalidates its citations and the summaries built from it before the next run.
func TestChangeRevocationAndExpiryInvalidateCitationsAndSummaries(t *testing.T) {
	root, m := fixtures(t)
	c, n := id(m, "tenant-a/contract.txt"), id(m, "tenant-a/notes.txt")
	claim := []Claim{{Text: "fee", Source: c, Start: 3, End: 3, Excerpt: "setup fee is 120 USD"}}
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	digestOf := func(id string) string {
		for _, s := range m.Sources {
			if s.ID == id {
				return s.Digest
			}
		}
		return ""
	}
	sums := []Summary{{ID: "contract-brief", DependsOn: map[string]string{c: digestOf(c)}}, {ID: "contact-brief", DependsOn: map[string]string{n: digestOf(n)}}}
	if r := Rebuild(root, m, sums, nil, now); len(r) != 0 {
		t.Fatalf("nothing changed yet: %v", r)
	}
	// 1. the contract is edited
	if err := os.WriteFile(filepath.Join(root, "tenant-a/contract.txt"), []byte("Fee schedule\nSetup fee is 200 USD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := Validate(root, m, claim, nil, now)[0]; v.Status != "stale" {
		t.Errorf("edited source: %+v", v)
	}
	if r := Rebuild(root, m, sums, nil, now); len(r) != 1 || r[0] != "contract-brief" {
		t.Errorf("only the dependent summary must rebuild: %v", r)
	}
	// 2. access to the notes is revoked
	if v := Validate(root, m, []Claim{{Source: n, Start: 1, End: 1, Excerpt: "Call back"}}, map[string]bool{n: true}, now)[0]; v.Status != "revoked" {
		t.Errorf("revoked: %+v", v)
	}
	if r := Rebuild(root, m, sums, map[string]bool{n: true}, now); len(r) != 2 {
		t.Errorf("both summaries should rebuild: %v", r)
	}
	// 3. the grant expires
	if v := Validate(root, m, claim, nil, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))[0]; v.Status != "expired" {
		t.Errorf("expired: %+v", v)
	}
}

// The same manifest answers identically from a different copy of the snapshot: no session state is involved.
func TestUnchangedSnapshotValidatesOnAnotherRunner(t *testing.T) {
	root1, m := fixtures(t)
	root2 := t.TempDir()
	if err := os.CopyFS(root2, os.DirFS(root1)); err != nil {
		t.Fatal(err)
	}
	cl := []Claim{{Text: "fee", Source: id(m, "tenant-a/contract.txt"), Start: 3, End: 3, Excerpt: "setup fee is 120 USD"}}
	a, b := Validate(root1, m, cl, nil, time.Now())[0], Validate(root2, m, cl, nil, time.Now())[0]
	if a != b || a.Status != "verified" {
		t.Fatalf("%+v vs %+v", a, b)
	}
}
