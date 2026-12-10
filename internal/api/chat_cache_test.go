package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func TestModelChatForwardsContentBlocksAndCachedUsage(t *testing.T) {
	input, output := int64(9), int64(2)
	cachedRead, cachedWrite := int64(42), int64(0)
	backend := &fakeModelBackend{chat: modelgw.Completion{
		ID: "cmpl", Content: "ok",
		Usage: modelgw.Usage{InputTokens: &input, OutputTokens: &output, CachedReadTokens: &cachedRead, CachedWriteTokens: &cachedWrite},
	}}
	ts, _ := testServerWithModelGW(t, backend)
	profile := "cache-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	body := `{"model":"` + profile + `","messages":[{"role":"user","content":[{"type":"text","text":"hello","cache_control":{"type":"ephemeral"}}]}]}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bf-prompt-cache-auto-inject", "true")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"cached_read_tokens":42`) {
		t.Fatalf("cached usage missing from response: %s", raw)
	}
	if backend.gotOptions.PromptCacheAutoInject != "true" {
		t.Fatalf("prompt cache header not forwarded: %+v", backend.gotOptions)
	}
	if len(backend.gotMessages) != 1 || !strings.Contains(string(backend.gotMessages[0].ContentRaw), "cache_control") {
		t.Fatalf("content blocks not forwarded: %+v", backend.gotMessages)
	}
	var storedCached *int64
	if err := apiTestStore.DB.QueryRow(context.Background(), `SELECT cached_read_tokens FROM requests WHERE profile=$1 ORDER BY id DESC LIMIT 1`, profile).Scan(&storedCached); err != nil {
		t.Fatal(err)
	}
	if storedCached == nil || *storedCached != 42 {
		t.Fatalf("cached tokens not recorded: %v", storedCached)
	}
}

func TestChatRejectsInvalidPromptCacheHeader(t *testing.T) {
	ts, _ := testServerWithModelGW(t, &fakeModelBackend{})
	profile := "cache-header-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"`+profile+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bf-prompt-cache-auto-inject", "yes")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", resp.StatusCode)
	}
}

func TestChatAgentRejectsNonTextContent(t *testing.T) {
	ts, _ := testServerWithModelGW(t, &fakeModelBackend{})
	profile := "agent-image-" + randomID()
	key := seedModelRoute(t, profile, "codex")
	status, body := modelPost(t, ts, key, "/v1/chat/completions",
		`{"model":"`+profile+`","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`)
	if status != http.StatusBadRequest || !strings.Contains(body, "unsupported_content") {
		t.Fatalf("status=%d body=%s", status, body)
	}
}

func TestChatAgentFlattensTextBlocks(t *testing.T) {
	fake := &fakeTaskSubmitter{task: Task{ID: "t1", Status: "succeeded", Text: "ok"}}
	ts, _ := testServerWithModelGW(t, &fakeModelBackend{}, fake)
	profile := "agent-text-" + randomID()
	key := seedModelRoute(t, profile, "codex")
	status, body := modelPost(t, ts, key, "/v1/chat/completions",
		`{"model":"`+profile+`","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	if !strings.Contains(fake.input.Prompt, "user: hello") {
		t.Fatalf("text blocks not flattened: %q", fake.input.Prompt)
	}
}

func TestChatRejectsInvalidContent(t *testing.T) {
	ts, _ := testServerWithModelGW(t, &fakeModelBackend{})
	profile := "bad-content-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	cases := []struct{ name, content, want string }{
		{"missing content", "", "message content is required"},
		{"number content", `"content":42`, "content must be a string or an array"},
		{"array of strings", `"content":["x"]`, "content must be a string or an array"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			message := `{"role":"user"` + func() string {
				if tc.content == "" {
					return "}"
				}
				return "," + tc.content + "}"
			}()
			body := `{"model":"` + profile + `","messages":[` + message + `]}`
			status, response := modelPost(t, ts, key, "/v1/chat/completions", body)
			if status != http.StatusBadRequest || !strings.Contains(response, tc.want) {
				t.Fatalf("status=%d body=%s", status, response)
			}
		})
	}
}
