package webhooks

import (
	"testing"
	"time"
)

func TestBackoffConfigAndRedaction(t *testing.T) {
	if got := RetryBackoff(1); got != time.Second {
		t.Fatalf("attempt 1 backoff = %v, want 1s", got)
	}
	if got := RetryBackoff(2); got != 5*time.Second {
		t.Fatalf("attempt 2 backoff = %v, want 5s", got)
	}
	if got := RetryBackoff(20); got != time.Hour {
		t.Fatalf("capped backoff = %v, want 1h", got)
	}
	msg := redactError("POST fail: Bearer super-secret-tok gwk_123456789 whsec_abcdef123456")
	if msg == "" || msg == "POST fail: Bearer super-secret-tok gwk_123456789 whsec_abcdef123456" {
		t.Fatalf("expected secret redaction, got %q", msg)
	}
	now := time.Now().Unix()
	body := []byte(`{"event":"task.succeeded"}`)
	sig := Sign([]byte("my-secret"), now, body)
	if !VerifySignature(sig, []byte("my-secret"), now, body) {
		t.Fatal("VerifySignature should accept valid signature")
	}
	if VerifySignature(sig, []byte("wrong-secret"), now, body) {
		t.Fatal("VerifySignature must reject wrong secret")
	}
}
