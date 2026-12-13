package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func TestExecutionContractIdempotentReplayAfterInputDeletion(t *testing.T) {
	s := seed(t, 30)
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	fs, err := filedata.New(testDB, filedata.Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m, err := fs.Save(context.Background(), s.app, "", "input", "notes.txt", "text/plain", strings.NewReader("replay"))
	if err != nil {
		t.Fatal(err)
	}
	id := m.ID
	body := map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "READ_FILE notes.txt", "file_ids": []string{id}}}
	firstCode, first := submitWithBody(t, s, body, "replay-after-delete")
	if firstCode != http.StatusAccepted && firstCode != http.StatusOK {
		t.Fatalf("first submit status=%d body=%v", firstCode, first)
	}
	if err := fs.Delete(context.Background(), s.app, id); err != nil {
		t.Fatal(err)
	}
	secondCode, second := submitWithBody(t, s, body, "replay-after-delete")
	if secondCode != http.StatusAccepted && secondCode != http.StatusOK || second["id"] != first["id"] {
		t.Fatalf("replay status=%d body=%v first=%v", secondCode, second, first)
	}
}

func TestExecutionContractQueuedDeletedInputFails(t *testing.T) {
	s := seed(t, 30)
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	fs, err := filedata.New(testDB, filedata.Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m, err := fs.Save(context.Background(), s.app, "", "input", "queued.txt", "text/plain", strings.NewReader("queued"))
	if err != nil {
		t.Fatal(err)
	}
	code, out := submitWithBody(t, s, map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "read", "file_ids": []string{m.ID}}}, "")
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	if err := fs.Delete(context.Background(), s.app, m.ID); err != nil {
		t.Fatal(err)
	}
	id := taskID(t, out)
	_, _, _ = startWorker(t)
	waitStatus(t, id, "failed", 20*time.Second)
	var raw []byte
	if err := testDB.QueryRow(context.Background(), "SELECT error FROM tasks WHERE id=$1", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "input_unavailable") {
		t.Fatalf("deleted input error=%s", raw)
	}
}

func TestExecutionContractMalformedOutputRepairsAtMostOnce(t *testing.T) {
	s := seed(t, 30)
	_, _, _ = startWorker(t)
	code, out := submitWithBody(t, s, map[string]any{
		"profile":       s.profile,
		"input":         map[string]any{"instructions": "BAD_SCHEMA"},
		"output_schema": map[string]any{"type": "object", "required": []string{"answer"}, "properties": map[string]any{"answer": map[string]string{"type": "string"}}},
	}, "")
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "failed", 30*time.Second)
	var raw []byte
	var attempt int
	if err := testDB.QueryRow(context.Background(), "SELECT error,attempt FROM tasks WHERE id=$1", id).Scan(&raw, &attempt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "invalid_output") || attempt > 2 {
		t.Fatalf("malformed output error=%s attempts=%d", raw, attempt)
	}
}

func TestExecutionContractRateLimitFallsBack(t *testing.T) {
	s := seed(t, 30, "rate-a-primary", "rate-b-fallback")
	// Only the primary account is rate limited.
	if _, err := testDB.Exec(context.Background(), `UPDATE accounts SET config='{"fakecli_auth_failure":false}' WHERE id='rate-b-fallback'`); err != nil {
		t.Fatal(err)
	}
	_, _, _ = startWorker(t)
	code, out := submit(t, s, "FAIL_RATE then use fallback", "", 0)
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 30*time.Second)
	// Fallback happens inside one worker attempt; the request row records the account chain.
	var chain []byte
	if err := testDB.QueryRow(context.Background(), "SELECT attempts FROM requests WHERE task_id=$1", id).Scan(&chain); err != nil {
		t.Fatal(err)
	}
	first, second := strings.Index(string(chain), "rate-a-primary"), strings.Index(string(chain), "rate-b-fallback")
	if first < 0 || second < first {
		t.Fatalf("expected the limited account then the fallback, got %s", chain)
	}
}

func TestExecutionContractLostProviderSessionIsReconstructed(t *testing.T) {
	s := seed(t, 30)
	sid, _ := createTestSession(t, s)
	_, _, _ = startWorker(t)
	first := submitInSession(t, s, sid, "history turn")
	waitStatus(t, first, "succeeded", 20*time.Second)
	if _, err := testDB.Exec(context.Background(), `UPDATE sessions SET agent_session_id='lost-native' WHERE id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	second := submitInSession(t, s, sid, "LOSE_SESSION current turn")
	waitStatus(t, second, "succeeded", 30*time.Second)
	var raw []byte
	if err := testDB.QueryRow(context.Background(), "SELECT result FROM tasks WHERE id=$1", second).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "reconstructed") || !strings.Contains(string(raw), "history turn") {
		t.Fatalf("provider session was not reconstructed: %s", raw)
	}
}

// Keep these small adapters local to this contract file; the shared integration helpers
// intentionally expose only the normal task path.
func submitWithBody(t *testing.T, s seeded, body map[string]any, idem string) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	return res.Code, out
}
