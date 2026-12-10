package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWorkspace(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	repo := filepath.Join(root, "repo")
	nested := filepath.Join(root, "group", "app")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(root, "file.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := ResolveWorkspace("", "repo"); !errors.Is(err, ErrWorkspaceNotAllowed) {
		t.Fatalf("empty root err=%v, want ErrWorkspaceNotAllowed", err)
	}
	if _, err := ResolveWorkspace("relative-root", "repo"); !errors.Is(err, ErrWorkspaceNotAllowed) {
		t.Fatalf("relative root err=%v, want ErrWorkspaceNotAllowed", err)
	}

	got, err := ResolveWorkspace(root, "repo")
	if err != nil {
		t.Fatalf("valid repo failed: %v", err)
	}
	want, _ := filepath.EvalSymlinks(repo)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := ResolveWorkspace(root, "group/app"); err != nil {
		t.Fatalf("nested repo failed: %v", err)
	}

	for _, bad := range []string{"", "   ", ".", "..", "../outside", "group/../repo", repo, "/etc", "missing", "file.txt"} {
		if _, err := ResolveWorkspace(root, bad); !errors.Is(err, ErrInvalidWorkspace) {
			t.Fatalf("ResolveWorkspace(%q) err=%v, want ErrInvalidWorkspace", bad, err)
		}
	}

	escape := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := ResolveWorkspace(root, "escape"); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatalf("symlink escape err=%v, want ErrInvalidWorkspace", err)
	}

	selfLink := filepath.Join(root, "self")
	if err := os.Symlink(root, selfLink); err == nil {
		if _, err := ResolveWorkspace(root, "self"); !errors.Is(err, ErrInvalidWorkspace) {
			t.Fatalf("self symlink err=%v, want ErrInvalidWorkspace", err)
		}
	}
}
