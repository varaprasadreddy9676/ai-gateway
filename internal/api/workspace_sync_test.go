package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hsum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func man(files map[string]string, extra string) string {
	var parts []string
	for p, c := range files {
		parts = append(parts, fmt.Sprintf(`{"path":%q,"size":%d,"sha256":%q}`, p, len(c), hsum(c)))
	}
	return `{"files":[` + strings.Join(parts, ",") + `]` + extra + `}`
}

func TestWorkspaceDeltaSync(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{"quota_bytes":1000}`)
	base := "/v1/workspaces/" + id
	v1 := map[string]string{"a.txt": "alpha", "d/b.txt": "beta", "c.txt": "alpha"}
	_, _, plan := wsDo(t, f, f.key, "POST", base+"/sync/plan", man(v1, ""), nil)
	var p struct {
		Missing    []string `json:"missing"`
		NeedUpload []string `json:"need_upload"`
	}
	_ = json.Unmarshal([]byte(plan), &p)
	if len(p.Missing) != 3 || len(p.NeedUpload) != 3 {
		t.Fatalf("plan: %s", plan)
	}
	// commit before staging is refused and changes nothing
	if status, _, body := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v1, ""), nil); status != 409 || !strings.Contains(body, "bytes_not_staged") {
		t.Fatalf("unstaged commit: %d %s", status, body)
	}
	// wrong bytes for a digest are rejected
	if status, _, _ := wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum("alpha"), "tampered", nil); status != 422 {
		t.Fatalf("digest mismatch: %d", status)
	}
	wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum("alpha"), "alpha", nil)
	// resume: the plan now reports alpha as staged, only beta needs upload
	_, _, plan = wsDo(t, f, f.key, "POST", base+"/sync/plan", man(v1, ""), nil)
	if !strings.Contains(plan, `"already_staged":["a.txt","c.txt"]`) || !strings.Contains(plan, `"need_upload":["d/b.txt"]`) {
		t.Fatalf("resume plan: %s", plan)
	}
	wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum("beta"), "beta", nil)
	// dry run commits nothing
	_, _, dry := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v1, `,"dry_run":true`), nil)
	if !strings.Contains(dry, `"dry_run":true`) {
		t.Fatal(dry)
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", base+"/files/a.txt", "", nil); status != 404 {
		t.Fatal("dry run wrote a file")
	}
	status, _, res := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v1, ""), nil)
	if status != 200 || !strings.Contains(res, `"committed":true`) || !strings.Contains(res, `"bytes_transferred":14`) {
		t.Fatalf("commit: %d %s", status, res)
	}
	if _, _, got := wsDo(t, f, f.key, "GET", base+"/files/d/b.txt", "", nil); got != "beta" {
		t.Fatalf("content %q", got)
	}
	// second round: one changed, one unchanged, new file reusing existing content (no upload), extra file stays without mirror
	v2 := map[string]string{"a.txt": "alpha2", "d/b.txt": "beta", "copy.txt": "beta"}
	wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum("alpha2"), "alpha2", nil)
	status, _, res = wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v2, ""), nil)
	if status != 200 || !strings.Contains(res, `"bytes_reused":4`) || !strings.Contains(res, `"unchanged":["d/b.txt"]`) || !strings.Contains(res, `"removed":0`) {
		t.Fatalf("round 2: %d %s", status, res)
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", base+"/files/c.txt", "", nil); status != 200 {
		t.Fatal("non-mirror sync removed a file")
	}
	// stale base revision
	if status, _, _ := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v2, `,"base_revision":1`), nil); status != 409 {
		t.Fatalf("stale base: %d", status)
	}
	// mirror removes c.txt
	status, _, res = wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v2, `,"mirror":true`), nil)
	if status != 200 || !strings.Contains(res, `"removed":1`) {
		t.Fatalf("mirror: %d %s", status, res)
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", base+"/files/c.txt", "", nil); status != 404 {
		t.Fatal("mirror left c.txt")
	}
	_, _, ws := wsDo(t, f, f.key, "GET", base, "", nil)
	if !strings.Contains(ws, `"file_count":3`) || !strings.Contains(ws, `"used_bytes":14`) {
		t.Fatalf("accounting: %s", ws)
	}
	// invalid manifest and quota
	if status, _, _ := wsDo(t, f, f.key, "POST", base+"/sync/plan", `{"files":[{"path":"../x","size":1,"sha256":"`+hsum("x")+`"}]}`, nil); status != 400 {
		t.Fatal(status)
	}
	big := strings.Repeat("z", 2000)
	wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum(big), big, nil)
	if status, _, _ := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(map[string]string{"big": big}, ""), nil); status != 413 {
		t.Fatalf("quota: %d", status)
	}
}

func TestSyncPlanPagination(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{"quota_bytes":100000}`)
	base := "/v1/workspaces/" + id
	files := map[string]string{}
	for i := 0; i < 7; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("content-%d", i)
	}
	seen := map[string]bool{}
	after := ""
	for page := 0; page < 10; page++ {
		url := base + "/sync/plan?limit=3"
		if after != "" {
			url += "&after=" + after
		}
		_, _, body := wsDo(t, f, f.key, "POST", url, man(files, ""), nil)
		var p struct {
			Missing   []string       `json:"missing"`
			Counts    map[string]int `json:"counts"`
			Truncated bool           `json:"truncated"`
			NextAfter string         `json:"next_after"`
		}
		if err := json.Unmarshal([]byte(body), &p); err != nil || p.Counts["missing"] != 7 {
			t.Fatalf("page %d: %s", page, body)
		}
		if len(p.Missing) > 3 {
			t.Fatalf("page larger than limit: %s", body)
		}
		for _, m := range p.Missing {
			if seen[m] {
				t.Fatalf("path repeated across pages: %s", m)
			}
			seen[m] = true
		}
		if !p.Truncated {
			break
		}
		after = p.NextAfter
	}
	if len(seen) != 7 {
		t.Fatalf("paging lost entries: %v", seen)
	}
}

func TestSyncCommitRollsBackWhenTheDatabaseStepFails(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{"quota_bytes":100000}`)
	base := "/v1/workspaces/" + id
	v1 := map[string]string{"a.txt": "one", "b.txt": "two"}
	for _, c := range v1 {
		wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum(c), c, nil)
	}
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v1, ""), nil); st != 200 {
		t.Fatalf("seed commit: %d %s", st, b)
	}
	v2 := map[string]string{"a.txt": "ONE-CHANGED", "c.txt": "new"}
	for _, c := range v2 {
		wsDo(t, f, f.key, "PUT", base+"/sync/stage/"+hsum(c), c, nil)
	}
	syncFaultAfterSwap = func() error { return fmt.Errorf("injected") }
	st, _, body := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v2, `,"mirror":true`), nil)
	syncFaultAfterSwap = nil
	if st != 500 {
		t.Fatalf("expected failure, got %d %s", st, body)
	}
	// previous content is restored: a.txt and b.txt as before, c.txt absent
	for p, want := range map[string]string{"a.txt": "one", "b.txt": "two"} {
		if _, _, got := wsDo(t, f, f.key, "GET", base+"/files/"+p, "", nil); got != want {
			t.Fatalf("%s = %q, want %q", p, got, want)
		}
	}
	if st, _, _ := wsDo(t, f, f.key, "GET", base+"/files/c.txt", "", nil); st != 404 {
		t.Fatalf("c.txt leaked: %d", st)
	}
	// the same commit then succeeds
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/sync/commit", man(v2, `,"mirror":true`), nil); st != 200 {
		t.Fatalf("retry: %d %s", st, b)
	}
}

func TestRetainedRevisionsLifecycleLimitsAndScoping(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	t.Setenv("GW_WORKSPACE_MAX_RETAINED", "2")
	f := newMediaFixture(t)
	id := newWS(t, f, `{}`)
	base := "/v1/workspaces/" + id
	put := func(p, c string) { wsDo(t, f, f.key, "PUT", base+"/files/"+p, c, nil) }
	put("a.txt", "r1")
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/revisions", `{"ttl_seconds":-5}`, nil); st != 400 {
		t.Fatalf("negative ttl: %d %s", st, b)
	}
	st, _, b := wsDo(t, f, f.key, "POST", base+"/revisions", "", nil)
	if st != 201 || !strings.Contains(b, `"revision":1`) {
		t.Fatalf("retain: %d %s", st, b)
	}
	if st, _, _ := wsDo(t, f, f.key, "POST", base+"/revisions", "", nil); st != 200 {
		t.Fatalf("idempotent: %d", st)
	}
	put("a.txt", "r2")
	if st, _, _ := wsDo(t, f, f.key, "POST", base+"/revisions", "", nil); st != 201 {
		t.Fatal("second revision")
	}
	put("a.txt", "r3")
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/revisions", "", nil); st != 409 || !strings.Contains(b, "retention_limit") {
		t.Fatalf("limit: %d %s", st, b)
	}
	_, _, list := wsDo(t, f, f.key, "GET", base+"/revisions", "", nil)
	if !strings.Contains(list, `"current_revision":3`) || strings.Count(list, `"manifest_digest"`) != 2 {
		t.Fatalf("list: %s", list)
	}
	// the retained bytes survive later writes
	root := os.Getenv("GW_WORKSPACES_DIR")
	if got, _ := os.ReadFile(filepath.Join(root, ".retained", id, "1", "a.txt")); string(got) != "r1" {
		t.Fatalf("retained bytes changed: %q", got)
	}
	if st, _, _ := wsDo(t, f, f.key, "DELETE", base+"/revisions/9", "", nil); st != 404 {
		t.Fatal("release unknown")
	}
	if st, _, _ := wsDo(t, f, f.key, "DELETE", base+"/revisions/1", "", nil); st != 204 {
		t.Fatal("release")
	}
	// deleting the workspace removes whatever is still retained
	wsDo(t, f, f.key, "DELETE", base, "", nil)
	if _, err := os.Stat(filepath.Join(root, ".retained", id)); err == nil {
		t.Fatal("retained trees left behind after workspace delete")
	}
}
