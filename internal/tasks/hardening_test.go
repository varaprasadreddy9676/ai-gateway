package tasks

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/mount"
)

func TestCredentialCopySkipsSymlinks(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	secret := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(secret, []byte("sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(src, "auth.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	regular := filepath.Join(src, "regular.json")
	if err := os.WriteFile(regular, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(regular, filepath.Join(src, ".credentials.json")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", credentialCopyScript("codex", nil), "sh", src, dst)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("copy command: %v: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dst, "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("symlink credential copied: %v", err)
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "sentinel" {
		t.Fatalf("symlink target changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected credential path copied: %v", err)
	}
	agySrc, agyDst := t.TempDir(), t.TempDir()
	keyringDir := filepath.Join(agySrc, ".local/share/keyrings")
	if err := os.MkdirAll(filepath.Join(keyringDir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keyringDir, "nested", "key"), []byte("regular"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(keyringDir, "link")); err != nil {
		t.Fatal(err)
	}
	agyCmd := exec.Command("sh", "-c", credentialCopyScript("agy", nil), "sh", agySrc, agyDst)
	if output, err := agyCmd.CombinedOutput(); err != nil {
		t.Fatalf("agy copy command: %v: %s", err, output)
	}
	if got, err := os.ReadFile(filepath.Join(agyDst, ".local/share/keyrings/nested/key")); err != nil || string(got) != "regular" {
		t.Fatalf("regular keyring file not copied: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(agyDst, ".local/share/keyrings/link")); !os.IsNotExist(err) {
		t.Fatalf("keyring symlink copied: %v", err)
	}
	host := helperHostConfig([]mount.Mount{{Target: "/state"}}, false)
	if !host.ReadonlyRootfs || host.Resources.PidsLimit == nil || host.Resources.Memory <= 0 || host.NetworkMode != "none" || !containsOption(host.SecurityOpt, "no-new-privileges:true") {
		t.Fatalf("helper container is not hardened: %+v", host)
	}
}

func containsOption(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestStderrRedacted(t *testing.T) {
	err := errors.New("CLI exited 7: Authorization: Bearer super-secret-token and code=oauth-value")
	got := errorString(err)
	for _, secret := range []string{"super-secret-token", "oauth-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("stderr secret persisted: %q", got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("redaction marker missing: %q", got)
	}
	if !bytes.Contains(nullJSON(err).([]byte), []byte("[REDACTED]")) {
		t.Fatal("request error JSON was not redacted")
	}
}

func TestOnlyErrorEventsRedacted(t *testing.T) {
	if redactedEventTypes["attempt_started"] || redactedEventTypes["message"] || redactedEventTypes["delta"] || redactedEventTypes["usage"] {
		t.Fatal("answers and routing events must not be redacted")
	}
	if !redactedEventTypes["attempt_failed"] {
		t.Fatal("error events must be redacted")
	}
}
