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
