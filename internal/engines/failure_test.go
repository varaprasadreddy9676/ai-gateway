package engines

import (
	"errors"
	"fmt"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		message string
		want    FailureKind
	}{
		{"authentication expired", FailureAuth},
		{"CLI exited 42: authentication expired", FailureAuth},
		{"Invalid API key provided", FailureAuth},
		{"Your session has expired. Please log in again.", FailureAuth},
		{"Rate limit reached for gpt-4o", FailureRateLimited},
		{"429 Too Many Requests", FailureRateLimited},
		{"The server is overloaded, try again later", FailureRateLimited},
		{"request timed out after 600s", FailureTimeout},
		{"context deadline exceeded", FailureTimeout},
		{"The 'gpt-x' model is not supported when using Codex with a ChatGPT account.", FailureInvalidRequest},
		{"context length exceeded", FailureInvalidRequest},
		{"connection reset by peer", FailureUnknown},
		{"connection to port 4290 failed", FailureUnknown},
		{"", FailureUnknown},
	}
	for _, tc := range cases {
		if got := Classify(tc.message); got != tc.want {
			t.Errorf("Classify(%q) = %q, want %q", tc.message, got, tc.want)
		}
	}
}

func TestFailureErrorAndAccountFault(t *testing.T) {
	failure := NewFailure("codex", "authentication expired")
	if failure.Error() != "codex reported: authentication expired" {
		t.Fatalf("Error() = %q", failure.Error())
	}
	if !failure.AccountFault() {
		t.Fatal("auth failure should be an account fault")
	}
	if NewFailure("codex", "model not found").AccountFault() {
		t.Fatal("an invalid request is not an account fault")
	}
	if (&Failure{Engine: "agy", Kind: FailureEngine, Message: "output contained no final result"}).Error() != "agy reported: output contained no final result" {
		t.Fatalf("engine failure Error() = %q", (&Failure{Engine: "agy", Kind: FailureEngine, Message: "output contained no final result"}).Error())
	}
}

func TestKindOfUnwraps(t *testing.T) {
	failure := NewFailure("claude_code", "rate limit reached")
	if got := KindOf(fmt.Errorf("attempt failed: %w", failure)); got != FailureRateLimited {
		t.Fatalf("KindOf(wrapped) = %q", got)
	}
	if got := KindOf(errors.New("plain error")); got != FailureUnknown {
		t.Fatalf("KindOf(plain) = %q", got)
	}
}

func TestParseReturnsClassifiedFailures(t *testing.T) {
	cases := []struct {
		name   string
		engine string
		raw    string
		want   FailureKind
	}{
		{"codex auth", "codex", `{"type":"error","message":"authentication expired"}`, FailureAuth},
		{"codex unsupported model", "codex", `{"type":"turn.failed","error":{"message":"model is not supported"}}`, FailureInvalidRequest},
		{"claude invalid key", "claude_code", `{"type":"result","is_error":true,"result":"Invalid API key"}`, FailureAuth},
		{"agy failed status", "agy", `{"event":"result","result":{"status":"FAILED","error":"rate limit reached"}}`, FailureRateLimited},
	}
	adapters := map[string]Adapter{"codex": Codex{}, "claude_code": ClaudeCode{}, "agy": Agy{}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := adapters[tc.engine].Parse([]byte(tc.raw), nil)
			if err == nil {
				t.Fatal("Parse returned no error")
			}
			if got := KindOf(err); got != tc.want {
				t.Fatalf("kind = %q, want %q (error: %v)", got, tc.want, err)
			}
		})
	}
}
