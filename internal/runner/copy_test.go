package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyWorkspace(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "copy")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "run.sh"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "data.txt"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("run.sh", filepath.Join(src, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := CopyWorkspace(src, dst); err != nil {
		t.Fatal(err)
	}

	if data, err := os.ReadFile(filepath.Join(dst, "sub", "data.txt")); err != nil || string(data) != "data" {
		t.Fatalf("copied file = %q, %v", data, err)
	}
	script, err := os.Stat(filepath.Join(dst, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if script.Mode().Perm()&0111 == 0 || script.Mode().Perm()&0222 == 0 {
		t.Fatalf("script mode = %v, want executable and writable in the copy", script.Mode())
	}
	dir, err := os.Stat(filepath.Join(dst, "sub"))
	if err != nil || dir.Mode().Perm() != 0777 {
		t.Fatalf("directory mode = %v, %v", dir.Mode(), err)
	}
	if link, err := os.Readlink(filepath.Join(dst, "link")); err != nil || link != "run.sh" {
		t.Fatalf("symlink = %q, %v", link, err)
	}
	if _, err := os.Stat(filepath.Join(src, "..", "copy")); err == nil {
		t.Fatal("copy escaped its destination")
	}
	if _, err := os.Stat(filepath.Join(src, "sub", "data.txt")); err != nil {
		t.Fatalf("source was modified: %v", err)
	}
}

func TestCopyWorkspaceSizeLimit(t *testing.T) {
	t.Setenv("GW_WORKSPACE_COPY_MAX_BYTES", "2")
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "big.txt"), []byte("three"), 0644); err != nil {
		t.Fatal(err)
	}
	err := CopyWorkspace(src, filepath.Join(t.TempDir(), "copy"))
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("CopyWorkspace error = %v, want the size limit", err)
	}
}

func TestCopyWorkspaceMissingSource(t *testing.T) {
	err := CopyWorkspace(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "copy"))
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CopyWorkspace error = %v, want a not-exist error", err)
	}
}
