package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveTargetAndApply(t *testing.T) {
	readRoot := t.TempDir()
	writeRoot := t.TempDir()
	outside := t.TempDir()

	jobDir := filepath.Join(readRoot, "job-1", "src")
	if err := os.MkdirAll(jobDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jobDir, "main.go"), []byte("package main"), 0o600); err != nil {
		t.Fatal(err)
	}

	rwDir := filepath.Join(writeRoot, "job-2")
	if err := os.MkdirAll(rwDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rwDir, "out.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlink escape inside jobDir
	if err := os.Symlink(outside, filepath.Join(jobDir, "escape")); err != nil {
		t.Fatal(err)
	}

	// Valid acl_read apply counts dirs & files and rejects escaping symlink when encountered
	var applied []string
	mockApplier := func(_ context.Context, path string, isDir bool, uid int, writable bool) error {
		if uid != 1000 {
			t.Fatalf("expected uid 1000, got %d", uid)
		}
		if writable {
			t.Fatal("acl_read must not grant write")
		}
		applied = append(applied, path)
		return nil
	}
	_, err := Apply(t.Context(), ApplyRequest{
		Mode:      ModeACLRead,
		RunnerUID: 1000,
		RunnerGID: 1000,
		ReadRoot:  readRoot,
		WriteRoot: writeRoot,
		ReqRoot:   readRoot,
		RelPath:   "job-1/src",
		Recursive: true,
	}, mockApplier)
	if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected symlink escape ErrInvalidPath, got %v", err)
	}

	// Remove escaping symlink -> clean apply succeeds
	_ = os.Remove(filepath.Join(jobDir, "escape"))
	applied = nil
	res, err := Apply(t.Context(), ApplyRequest{
		Mode:      ModeACLRead,
		RunnerUID: 1000,
		RunnerGID: 1000,
		ReadRoot:  readRoot,
		WriteRoot: writeRoot,
		ReqRoot:   readRoot,
		RelPath:   "job-1/src",
		Recursive: true,
	}, mockApplier)
	if err != nil {
		t.Fatalf("clean Apply failed: %v", err)
	}
	if res.DirsUpdated != 1 || res.FilesUpdated != 1 || len(applied) == 0 {
		t.Fatalf("unexpected counts: %+v applied=%v", res, applied)
	}

	// acl_write without explicit path must be refused
	_, err = Apply(t.Context(), ApplyRequest{
		Mode:      ModeACLWrite,
		RunnerUID: 1000,
		RunnerGID: 1000,
		ReadRoot:  readRoot,
		WriteRoot: writeRoot,
		ReqRoot:   writeRoot,
		RelPath:   "",
		Recursive: true,
	}, mockApplier)
	if !errors.Is(err, ErrWriteRequiresPath) {
		t.Fatalf("expected ErrWriteRequiresPath, got %v", err)
	}

	// acl_write targeting readRoot must be refused
	_, err = Apply(t.Context(), ApplyRequest{
		Mode:      ModeACLWrite,
		RunnerUID: 1000,
		RunnerGID: 1000,
		ReadRoot:  readRoot,
		WriteRoot: writeRoot,
		ReqRoot:   readRoot,
		RelPath:   "job-1/src",
		Recursive: true,
	}, mockApplier)
	if !errors.Is(err, ErrInvalidRoot) {
		t.Fatalf("expected ErrInvalidRoot for acl_write on readRoot, got %v", err)
	}

	// CheckRunnerAccess returns ErrPermissionDenied when runner UID != file owner UID on 0700 tree
	err = CheckRunnerAccess(t.Context(), jobDir, os.Getuid()+999, os.Getgid()+999, false)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
	// Matching owner UID succeeds for read
	if err := CheckRunnerAccess(t.Context(), jobDir, os.Getuid(), os.Getgid(), true); err != nil {
		t.Fatalf("owner UID should have rw access: %v", err)
	}
}
