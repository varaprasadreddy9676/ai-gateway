package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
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
		{"page unverifiable", item("notes.txt", `{"type":"page","page":1}`, ``), "unverifiable", "not_derived"},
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

func TestEvidenceAnchorsForDocxPartsAndLines(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{}`)
	base := "/v1/workspaces/" + id
	wsDo(t, f, f.key, "PUT", base+"/files/memo.docx", string(docadapt.BuildDOCXWithParts([]string{"Fee is 100", "Term is 12 months"}, []string{"CONFIDENTIAL"}, []string{"Page 1"})), nil)
	wsDo(t, f, f.key, "PUT", base+"/files/run.log", "start\nfail 7\nend\n", nil)
	verify := func(path, anchor, extra string) (string, string) {
		_, _, body := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[{"workspace_id":"`+id+`","path":"`+path+`","anchor":`+anchor+extra+`}]}`, nil)
		var out struct {
			Results []struct{ Status, Reason string } `json:"results"`
		}
		_ = json.Unmarshal([]byte(body), &out)
		if len(out.Results) != 1 {
			t.Fatalf("%s: %s", path, body)
		}
		return out.Results[0].Status, out.Results[0].Reason
	}
	// a docx has no canonical text until it is derived
	if st, why := verify("memo.docx", `{"type":"part","part":"header:1"}`, ``); st != "unverifiable" || !strings.Contains(why, "not_derived") {
		t.Fatalf("before derive: %s %s", st, why)
	}
	if code, _, body := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"memo.docx"}`, nil); code != 201 {
		t.Fatalf("derive: %d %s", code, body)
	}
	cases := []struct{ name, anchor, extra, status, reason string }{
		{"header part", `{"type":"part","part":"header:1"}`, `,"excerpt":"CONFIDENTIAL"`, "verified", "excerpt_matches"},
		{"footer part", `{"type":"part","part":"footer:1"}`, ``, "verified", "anchor_in_bounds"},
		{"body part", `{"type":"part","part":"body"}`, `,"excerpt":"Term is 12 months"`, "verified", "excerpt_matches"},
		{"excerpt in the wrong part", `{"type":"part","part":"footer:1"}`, `,"excerpt":"CONFIDENTIAL"`, "invalid", "excerpt_mismatch"},
		{"no such part", `{"type":"part","part":"table:9"}`, ``, "invalid", "no such part"},
		{"part name missing", `{"type":"part"}`, ``, "invalid", "anchor_out_of_bounds"},
		{"line in derived text", `{"type":"line","start":2,"end":2}`, `,"excerpt":"Term is 12 months"`, "verified", "excerpt_matches"},
		{"line past the text", `{"type":"line","start":1,"end":9}`, ``, "invalid", "anchor_out_of_bounds"},
	}
	for _, c := range cases {
		if st, why := verify("memo.docx", c.anchor, c.extra); st != c.status || !strings.Contains(why, c.reason) {
			t.Errorf("%s: %s %s", c.name, st, why)
		}
	}
	// logs are checked line by line against the file itself
	if st, why := verify("run.log", `{"type":"line","start":2,"end":2}`, `,"excerpt":"fail 7"`); st != "verified" || !strings.Contains(why, "excerpt_matches") {
		t.Errorf("log line: %s %s", st, why)
	}
	if st, why := verify("run.log", `{"type":"line","start":4,"end":4}`, ``); st != "invalid" || !strings.Contains(why, "anchor_out_of_bounds") {
		t.Errorf("log past end: %s %s", st, why)
	}
}
