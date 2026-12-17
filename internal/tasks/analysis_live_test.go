package tasks_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

// These tests run the analysis path for real: a digest-pinned image served from a throwaway local
// registry, the gateway worker, read-only data mounts and Docker. The program is the deterministic fake
// CLI (exact decimal arithmetic, no model, no credentials), which stands in for a generated script. They
// show the gateway's controls and manifest working end to end; they do not exercise the Python data
// stack of the production analysis image, which is not built in this repository's CI.

var digestRe = regexp.MustCompile(`digest: (sha256:[0-9a-f]{64})`)

// pinnedAnalysisImage pushes the fake CLI image to a local registry and returns name@sha256:digest.
func pinnedAnalysisImage(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no free port:", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	out, err := exec.Command("docker", "run", "-d", "--rm", "-p", fmt.Sprintf("127.0.0.1:%d:5000", port), "registry:2").Output()
	if err != nil {
		t.Skip("local registry could not start:", err)
	}
	reg := strings.TrimSpace(string(out))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", reg).Run() })
	for i := 0; ; i++ {
		if res, e := http.Get(fmt.Sprintf("http://127.0.0.1:%d/v2/", port)); e == nil {
			res.Body.Close()
			break
		}
		if i > 60 {
			t.Skip("local registry did not become ready")
		}
		time.Sleep(250 * time.Millisecond)
	}
	tag := fmt.Sprintf("localhost:%d/gw/analysis:test", port)
	if o, e := exec.Command("docker", "tag", "gw-fakecli:test", tag).CombinedOutput(); e != nil {
		t.Fatalf("tag: %s", o)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })
	push, e := exec.Command("docker", "push", tag).CombinedOutput()
	m := digestRe.FindSubmatch(push)
	if e != nil || m == nil {
		t.Skip("push to the local registry failed: " + string(push))
	}
	return fmt.Sprintf("localhost:%d/gw/analysis@%s", port, m[1])
}

func analysisTask(t *testing.T, s seeded, instructions string, mounts []map[string]any, wait int) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": instructions, "workspaces": mounts, "analysis": map[string]any{"allow_code_execution": true, "seed": 42}}})
	url := "/v1/tasks"
	if wait > 0 {
		url += fmt.Sprintf("?wait=%d", wait)
	}
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	return res.Code, out
}

// artifactBytes lists a task's artifacts and returns name -> content.
func artifactBytes(t *testing.T, s seeded, id string) map[string][]byte {
	t.Helper()
	srv := httptest.NewServer(appServer)
	defer srv.Close()
	get := func(path string) []byte {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+s.key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, b)
		}
		return b
	}
	var list []files.Metadata
	if err := json.Unmarshal(get("/v1/tasks/"+id+"/artifacts"), &list); err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range list {
		out[f.Name] = get("/v1/files/" + f.ID + "/content")
	}
	return out
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

const reconcileCSV = "id,amount\na1,0.10\na2,0.20\na3,100.05\na4,-3.30\na3,5.00\n"

// The fixed reconciliation fixture gives exact decimal totals and identical output rows on every clean
// run, and the manifest records the pinned image, the input manifest and a checksum of each output.
func TestLiveAnalysisReconciliationIsExactAndReproducible(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	ref := pinnedAnalysisImage(t)
	t.Setenv("GW_ANALYSIS_IMAGE", ref)
	s := seed(t, 60)
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	ws := "ws_recon_" + s.app
	mkWorkspace(t, dir, ws, s.app, 1, map[string]string{"ledger.csv": reconcileCSV})
	_, _, _ = startWorker(t)

	var manifests [2][]byte
	var outputs [2]map[string][]byte
	for i := 0; i < 2; i++ {
		code, out := analysisTask(t, s, "ANALYZE data ledger.csv", []map[string]any{{"id": ws, "alias": "data"}}, 60)
		if code != http.StatusOK {
			t.Fatalf("run %d: %d %v", i, code, out)
		}
		res, _ := out["result"].(map[string]any)
		if text, _ := res["text"].(string); !strings.Contains(text, "ANALYZED_TOTAL=102.05") || !strings.Contains(text, "EXCEPTIONS=2") {
			t.Fatalf("run %d result: %v", i, res["text"])
		}
		outputs[i] = artifactBytes(t, s, taskID(t, out))
		manifests[i] = outputs[i]["reproducibility.json"]
	}
	// exact totals and rows: 0.10+0.20+100.05-3.30+5.00 is 102.05 in decimal; binary floats would drift
	if got := string(outputs[0]["totals.json"]); got != `{"rows": 5, "total": "102.05"}` {
		t.Fatalf("totals: %s", got)
	}
	if got := string(outputs[0]["exceptions.csv"]); got != "id,amount\na4,-3.30\na3,5.00\n" {
		t.Fatalf("exception rows: %q", got)
	}
	// a second clean run reproduces every output byte for byte, and the manifest itself
	for _, name := range []string{"totals.json", "exceptions.csv", "analysis.py"} {
		if !bytes.Equal(outputs[0][name], outputs[1][name]) {
			t.Fatalf("%s differs between runs", name)
		}
	}
	if len(manifests[0]) == 0 || !bytes.Equal(manifests[0], manifests[1]) {
		t.Fatalf("manifest missing or not deterministic:\n%s\n---\n%s", manifests[0], manifests[1])
	}
	var m struct {
		Image       string  `json:"image"`
		ImageDigest string  `json:"image_digest"`
		Seed        *int64  `json:"seed"`
		Inputs      []any   `json:"inputs"`
		Scripts     []entry `json:"scripts"`
		Outputs     []entry `json:"outputs"`
	}
	if err := json.Unmarshal(manifests[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Image != ref || m.ImageDigest != ref[strings.Index(ref, "@")+1:] || m.Seed == nil || *m.Seed != 42 || len(m.Inputs) != 1 {
		t.Fatalf("manifest header: %+v", m)
	}
	if len(m.Scripts) != 1 || m.Scripts[0].Path != "analysis.py" || m.Scripts[0].SHA256 != sha(outputs[0]["analysis.py"]) {
		t.Fatalf("script entry: %+v", m.Scripts)
	}
	want := map[string]string{"totals.json": sha(outputs[0]["totals.json"]), "exceptions.csv": sha(outputs[0]["exceptions.csv"])}
	for _, o := range m.Outputs {
		if want[o.Path] != o.SHA256 {
			t.Fatalf("output checksum for %s: %s", o.Path, o.SHA256)
		}
		delete(want, o.Path)
	}
	if len(want) != 0 {
		t.Fatalf("outputs missing from the manifest: %v", want)
	}
	// the input is untouched and nothing is left behind
	if got, _ := os.ReadFile(filepath.Join(dir, ws, "ledger.csv")); string(got) != reconcileCSV {
		t.Fatalf("input changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".views")); err == nil {
		if entries, _ := os.ReadDir(filepath.Join(dir, ".views")); len(entries) != 0 {
			t.Fatalf("mount views left behind: %v", entries)
		}
	}
}

type entry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Timeout, cancellation, memory exhaustion and artifact floods all end the task cleanly: inputs stay
// intact, containers and views are reclaimed, and the cause is reported, not hidden.
func TestLiveAnalysisTimeoutCancellationAndResourceExhaustion(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	ref := pinnedAnalysisImage(t)
	t.Setenv("GW_ANALYSIS_IMAGE", ref)
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	_, _, r := startWorker(t)
	mount := func(s seeded) ([]map[string]any, string) {
		ws := fmt.Sprintf("ws_x_%s_%d", s.app, time.Now().UnixNano())
		mkWorkspace(t, dir, ws, s.app, 1, map[string]string{"ledger.csv": reconcileCSV})
		return []map[string]any{{"id": ws, "alias": "data"}}, ws
	}
	intact := func(ws string) {
		t.Helper()
		if got, _ := os.ReadFile(filepath.Join(dir, ws, "ledger.csv")); string(got) != reconcileCSV {
			t.Fatalf("input changed: %q", got)
		}
	}
	reclaimed := func(id string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) && len(taskContainers(t, r.Docker, id)) != 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if cs := taskContainers(t, r.Docker, id); len(cs) != 0 {
			t.Fatalf("containers remain: %+v", cs)
		}
		// the view is removed when the worker's attempt returns, a moment after the status changes
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			left := ""
			entries, _ := os.ReadDir(filepath.Join(dir, ".views"))
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), id+"-") {
					left = e.Name()
				}
			}
			if left == "" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("mount view left behind: %s", left)
			}
		}
	}

	// cancellation: the container runs the pinned image, then is removed
	s := seed(t, 60)
	mounts, ws := mount(s)
	code, out := analysisTask(t, s, "SLEEP_30", mounts, 0)
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("submit: %d %v", code, out)
	}
	id := taskID(t, out)
	var seen string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && seen == ""; time.Sleep(50 * time.Millisecond) {
		if cs := taskContainers(t, r.Docker, id); len(cs) > 0 {
			seen = cs[0].Image
		}
	}
	if seen != ref {
		t.Fatalf("the task did not run from the pinned image: %q (want %q)", seen, ref)
	}
	req := httptest.NewRequest(http.MethodDelete, "/v1/tasks/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	waitStatus(t, id, "cancelled", 10*time.Second)
	reclaimed(id)
	intact(ws)

	// timeout
	s = seed(t, 2)
	mounts, ws = mount(s)
	_, out = analysisTask(t, s, "SLEEP_20", mounts, 0)
	id = taskID(t, out)
	waitStatus(t, id, "timed_out", 15*time.Second)
	reclaimed(id)
	intact(ws)

	// memory exhaustion: the kernel kills the program; the task fails and says why it is not a success
	t.Setenv("GW_TASK_MEMORY", fmt.Sprint(96<<20))
	s = seed(t, 60)
	mounts, ws = mount(s)
	_, out = analysisTask(t, s, "HOG_MEMORY", mounts, 0)
	id = taskID(t, out)
	waitStatus(t, id, "failed", 30*time.Second)
	reclaimed(id)
	intact(ws)
	var errBody []byte
	_ = testDB.QueryRow(context.Background(), "SELECT error FROM tasks WHERE id=$1", id).Scan(&errBody)
	if len(errBody) == 0 {
		t.Fatal("a failed analysis task must carry an error")
	}
	t.Setenv("GW_TASK_MEMORY", "")

	// an artifact flood is truncated at the limit and reported; the task is not presented as clean
	t.Setenv("GW_TASK_ARTIFACT_MAX_COUNT", "2")
	s = seed(t, 60)
	mounts, ws = mount(s)
	code, out = analysisTask(t, s, "FILL_OUT", mounts, 60)
	if code != http.StatusOK {
		t.Fatalf("flood: %d %v", code, out)
	}
	res2, _ := out["result"].(map[string]any)
	if trunc, _ := res2["files_truncated"].(bool); !trunc {
		t.Fatalf("truncation not reported: %v", res2)
	}
	if got := artifactBytes(t, s, taskID(t, out)); len(got) > 3 { // 2 kept + reproducibility.json
		t.Fatalf("artifact limit not enforced: %d files", len(got))
	}
	intact(ws)
}
