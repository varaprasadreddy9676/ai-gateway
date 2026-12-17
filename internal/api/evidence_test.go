package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestEvidenceVerification(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{}`)
	base := "/v1/workspaces/" + id + "/files/"
	wsDo(t, f, f.key, "PUT", base+"notes.txt", "alpha\nbeta gamma\r\ndelta\n", nil)
	wsDo(t, f, f.key, "PUT", base+"fees.csv", "item,fee\nsetup,\"1,200\"\n", nil)
	wsDo(t, f, f.key, "PUT", base+"scan.bin", "a\x00b", nil)
	_, _, meta := wsDo(t, f, f.key, "GET", base+"notes.txt?meta=1", "", nil)
	digest := jsonField(t, meta, "sha256")
	item := func(path, anchor, extra string) string {
		return `{"workspace_id":"` + id + `","path":"` + path + `","anchor":` + anchor + extra + `}`
	}
	cases := []struct{ name, it, status, reason string }{
		{"line ok", item("notes.txt", `{"type":"line","start":2,"end":2}`, `,"excerpt":"beta gamma","digest":"`+digest+`"`), "verified", "excerpt_matches"},
		{"excerpt wrong", item("notes.txt", `{"type":"line","start":1,"end":1}`, `,"excerpt":"beta"`), "invalid", "excerpt_mismatch"},
		{"line past end", item("notes.txt", `{"type":"line","start":2,"end":9}`, ``), "invalid", "anchor_out_of_bounds"},
		{"stale digest", item("notes.txt", `{"type":"line","start":1,"end":1}`, `,"digest":"`+strings.Repeat("0", 64)+`"`), "invalid", "digest_mismatch"},
		{"not in scope", item("nope.txt", `{"type":"line","start":1,"end":1}`, ``), "invalid", "source_not_in_scope"},
		{"traversal", item("../x", `{"type":"line","start":1,"end":1}`, ``), "invalid", "invalid_path"},
		{"csv cell", item("fees.csv", `{"type":"cell","cell":"B2"}`, `,"excerpt":"1,200"`), "verified", "excerpt_matches"},
		{"csv cell oob", item("fees.csv", `{"type":"cell","cell":"C2"}`, ``), "invalid", "anchor_out_of_bounds"},
		{"page unverifiable", item("notes.txt", `{"type":"page","page":1}`, ``), "unverifiable", "document adapter"},
		{"timestamp unverifiable", item("notes.txt", `{"type":"timestamp","start_ms":0,"end_ms":10}`, ``), "unverifiable", "transcript"},
		{"binary unverifiable", item("scan.bin", `{"type":"line","start":1,"end":1}`, ``), "unverifiable", "binary_content"},
		{"unknown anchor", item("notes.txt", `{"type":"paragraph"}`, ``), "invalid", "unsupported_anchor_type"},
	}
	for _, c := range cases {
		status, _, body := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[`+c.it+`]}`, nil)
		var out struct {
			Results []struct{ Status, Reason string } `json:"results"`
		}
		_ = json.Unmarshal([]byte(body), &out)
		if status != 200 || len(out.Results) != 1 || out.Results[0].Status != c.status || !strings.Contains(out.Results[0].Reason, c.reason) {
			t.Errorf("%s: %d %s", c.name, status, body)
		}
	}
	// A revision that moved on is invalid; another application cannot verify against our workspace.
	if _, _, body := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[`+item("notes.txt", `{"type":"line","start":1,"end":1}`, `,"revision":1`)+`]}`, nil); !strings.Contains(body, "revision_changed") {
		t.Errorf("revision: %s", body)
	}
	other, otherKey := "ws-ev-"+randomID(), "gwk_"+strings.Repeat("7", 32)
	_, _ = apiTestStore.DB.Exec(ctxBackground(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	if _, _, body := wsDo(t, f, otherKey, "POST", "/v1/evidence/verify", `{"evidence":[`+item("notes.txt", `{"type":"line","start":1,"end":1}`, ``)+`]}`, nil); !strings.Contains(body, "source_not_in_scope") {
		t.Errorf("cross-application: %s", body)
	}
	// The response never echoes excerpt text and states that reads are not observed.
	_, _, body := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[`+item("notes.txt", `{"type":"line","start":2,"end":2}`, `,"excerpt":"beta gamma"`)+`]}`, nil)
	if strings.Contains(body, "beta gamma") || !strings.Contains(body, `"observed_reads":false`) {
		t.Errorf("response: %s", body)
	}
	if status, _, _ := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[]}`, nil); status != 400 {
		t.Error("empty evidence accepted")
	}
}

func ctxBackground() context.Context { return context.Background() }
