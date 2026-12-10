package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var (
	// ErrWorkspaceNotAllowed indicates workspace mounts are disabled or not permitted.
	ErrWorkspaceNotAllowed = errors.New("workspace mounts are not allowed")
	// ErrInvalidWorkspace indicates a workspace path is invalid, outside the configured root, or not a directory.
	ErrInvalidWorkspace = errors.New("invalid workspace path")
)

// ResolveWorkspace validates that root is an enabled absolute directory and that rel is a
// relative subdirectory inside root without ".." traversal or symlink escapes.
func ResolveWorkspace(root, rel string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" || !filepath.IsAbs(root) {
		return "", ErrWorkspaceNotAllowed
	}
	if rel == "" || strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, 0) {
		return "", ErrInvalidWorkspace
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", ErrInvalidWorkspace
	}
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", ErrInvalidWorkspace
		}
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", ErrInvalidWorkspace
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", ErrInvalidWorkspace
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil || !rootInfo.IsDir() {
		return "", ErrInvalidWorkspace
	}
	resolvedTarget, err := filepath.EvalSymlinks(filepath.Join(resolvedRoot, cleaned))
	if err != nil {
		return "", ErrInvalidWorkspace
	}
	relOut, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || relOut == "." || relOut == ".." || filepath.IsAbs(relOut) || strings.HasPrefix(relOut, ".."+string(filepath.Separator)) {
		return "", ErrInvalidWorkspace
	}
	info, err := os.Stat(resolvedTarget)
	if err != nil || !info.IsDir() {
		return "", ErrInvalidWorkspace
	}
	return resolvedTarget, nil
}

// ResolveWorkspaceFor applies the two-root policy. A writable request resolves only under the
// writable root, so it can never point at the read-only root. A read-only request tries the
// read-only root first and then the writable root, so a working copy there can also be read.
func ResolveWorkspaceFor(readRoot, writeRoot, rel string, writable bool) (string, error) {
	if writable {
		if writeRoot == "" {
			return "", ErrWorkspaceNotAllowed
		}
		return ResolveWorkspace(writeRoot, rel)
	}
	path, err := ResolveWorkspace(readRoot, rel)
	if err == nil {
		return path, nil
	}
	if writeRoot != "" {
		if writablePath, writeErr := ResolveWorkspace(writeRoot, rel); writeErr == nil {
			return writablePath, nil
		}
	}
	return "", err
}
