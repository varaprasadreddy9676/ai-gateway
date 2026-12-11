package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	ModeNone     = "none"
	ModeACLRead  = "acl_read"
	ModeACLWrite = "acl_write"
)

var (
	ErrModeDisabled      = errors.New("workspace access mode is none")
	ErrRootNotConfigured = errors.New("workspace root is not configured")
	ErrInvalidRoot       = errors.New("root does not match configured workspace root")
	ErrInvalidPath       = errors.New("invalid or escaping workspace path")
	ErrWriteRequiresPath = errors.New("acl_write requires an explicit relative path inside the writable root")
	ErrPermissionDenied  = errors.New("workspace permission denied for runner UID")
)

// ApplyRequest describes an ACL preparation operation on a workspace subtree.
type ApplyRequest struct {
	Mode      string
	RunnerUID int
	RunnerGID int
	ReadRoot  string
	WriteRoot string
	ReqRoot   string
	RelPath   string
	Recursive bool
}

// ApplyResult summarizes an executed ACL operation.
type ApplyResult struct {
	ResolvedRoot string
	ResolvedPath string
	DirsUpdated  int
	FilesUpdated int
}

// ACLApplier applies POSIX ACL entries to a single directory or file without a shell.
type ACLApplier func(ctx context.Context, path string, isDir bool, uid int, writable bool) error

// SetfaclApplier runs setfacl directly with explicit argv (never sh -c).
func SetfaclApplier(ctx context.Context, path string, isDir bool, uid int, writable bool) error {
	bin, err := exec.LookPath("setfacl")
	if err != nil {
		return errors.New("setfacl command unavailable on this host")
	}
	perm := "rX"
	if writable {
		if isDir {
			perm = "rwX"
		} else {
			perm = "rw"
		}
	}
	spec := fmt.Sprintf("u:%d:%s", uid, perm)
	args := []string{"-m", spec}
	if isDir {
		args = append(args, "-m", "d:"+spec)
	}
	args = append(args, path)
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("setfacl %s failed: %w (%s)", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ResolveTarget validates root, relPath, mode, and symlink containment inside the configured root.
func ResolveTarget(req ApplyRequest) (resolvedRoot string, resolvedTarget string, err error) {
	if req.Mode != ModeACLRead && req.Mode != ModeACLWrite {
		if req.Mode == "" || req.Mode == ModeNone {
			return "", "", ErrModeDisabled
		}
		return "", "", fmt.Errorf("unsupported mode %q", req.Mode)
	}
	readRoot := strings.TrimSpace(req.ReadRoot)
	writeRoot := strings.TrimSpace(req.WriteRoot)
	if readRoot == "" && writeRoot == "" {
		return "", "", ErrRootNotConfigured
	}
	reqRoot := strings.TrimSpace(req.ReqRoot)
	if reqRoot == "" {
		if req.Mode == ModeACLWrite {
			reqRoot = writeRoot
		} else {
			reqRoot = readRoot
		}
	}
	if reqRoot == "" || !filepath.IsAbs(reqRoot) {
		return "", "", ErrInvalidRoot
	}

	resolvedReqRoot, err := filepath.EvalSymlinks(reqRoot)
	if err != nil {
		return "", "", ErrInvalidRoot
	}

	var matched bool
	switch req.Mode {
	case ModeACLWrite:
		if writeRoot == "" {
			return "", "", ErrRootNotConfigured
		}
		rwResolved, rwErr := filepath.EvalSymlinks(writeRoot)
		if rwErr == nil && sameCleanPath(resolvedReqRoot, rwResolved) {
			resolvedRoot = rwResolved
			matched = true
		}
		if strings.TrimSpace(req.RelPath) == "" {
			return "", "", ErrWriteRequiresPath
		}
	case ModeACLRead:
		for _, candidate := range []string{readRoot, writeRoot} {
			if candidate == "" {
				continue
			}
			cResolved, cErr := filepath.EvalSymlinks(candidate)
			if cErr == nil && sameCleanPath(resolvedReqRoot, cResolved) {
				resolvedRoot = cResolved
				matched = true
				break
			}
		}
	}
	if !matched {
		return "", "", ErrInvalidRoot
	}

	rel := strings.TrimSpace(req.RelPath)
	if rel == "" {
		return resolvedRoot, resolvedRoot, nil
	}
	if strings.ContainsRune(rel, 0) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", "", ErrInvalidPath
	}
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", "", ErrInvalidPath
		}
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", ErrInvalidPath
	}
	joined := filepath.Join(resolvedRoot, cleaned)
	resolvedTarget, err = filepath.EvalSymlinks(joined)
	if err != nil {
		return "", "", ErrInvalidPath
	}
	if !isWithinRoot(resolvedRoot, resolvedTarget) {
		return "", "", ErrInvalidPath
	}
	return resolvedRoot, resolvedTarget, nil
}

// Apply validates the target, updates intermediate parent directory traverse permissions when inside root,
// and applies ACLs across dirs/files without crossing symlinks out of root.
func Apply(ctx context.Context, req ApplyRequest, applier ACLApplier) (ApplyResult, error) {
	if applier == nil {
		applier = SetfaclApplier
	}
	resolvedRoot, resolvedTarget, err := ResolveTarget(req)
	if err != nil {
		return ApplyResult{}, err
	}
	writable := req.Mode == ModeACLWrite

	// Grant read/traverse (non-writable) along intermediate directories between resolvedRoot and parent(resolvedTarget).
	if !sameCleanPath(resolvedRoot, resolvedTarget) {
		relFromRoot, _ := filepath.Rel(resolvedRoot, resolvedTarget)
		parts := strings.Split(filepath.Dir(relFromRoot), string(filepath.Separator))
		cur := resolvedRoot
		if err := applier(ctx, cur, true, req.RunnerUID, false); err != nil {
			return ApplyResult{}, err
		}
		for _, p := range parts {
			if p == "" || p == "." {
				continue
			}
			cur = filepath.Join(cur, p)
			if err := applier(ctx, cur, true, req.RunnerUID, false); err != nil {
				return ApplyResult{}, err
			}
		}
	}

	var res ApplyResult
	res.ResolvedRoot = resolvedRoot
	res.ResolvedPath = resolvedTarget

	info, err := os.Lstat(resolvedTarget)
	if err != nil {
		return res, ErrInvalidPath
	}
	if !req.Recursive || !info.IsDir() {
		if info.Mode()&fs.ModeSymlink != 0 {
			return res, ErrInvalidPath
		}
		if err := applier(ctx, resolvedTarget, info.IsDir(), req.RunnerUID, writable); err != nil {
			return res, err
		}
		if info.IsDir() {
			res.DirsUpdated = 1
		} else {
			res.FilesUpdated = 1
		}
		return res, nil
	}

	err = filepath.WalkDir(resolvedTarget, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type()&fs.ModeSymlink != 0 {
			linkTarget, e := filepath.EvalSymlinks(path)
			if e != nil || !isWithinRoot(resolvedRoot, linkTarget) {
				return ErrInvalidPath
			}
			return nil
		}
		if err := applier(ctx, path, d.IsDir(), req.RunnerUID, writable); err != nil {
			return err
		}
		if d.IsDir() {
			res.DirsUpdated++
		} else {
			res.FilesUpdated++
		}
		return nil
	})
	return res, err
}

// CheckRunnerAccess checks if runnerUID/runnerGID can read (and optionally write) target via POSIX mode bits or getfacl.
func CheckRunnerAccess(ctx context.Context, target string, runnerUID, runnerGID int, needWrite bool) error {
	info, err := os.Stat(target)
	if err != nil {
		return ErrInvalidPath
	}
	if posixAllows(info, runnerUID, runnerGID, needWrite) {
		return nil
	}
	if getfaclAllows(ctx, target, runnerUID, needWrite) {
		return nil
	}
	return ErrPermissionDenied
}

func posixAllows(info os.FileInfo, uid, gid int, needWrite bool) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	mode := uint32(info.Mode().Perm())
	var need uint32 = 0o4
	if info.IsDir() {
		need |= 0o1
	}
	if needWrite {
		need |= 0o2
	}
	if uid == 0 {
		return true
	}
	var granted uint32
	switch {
	case uint32(uid) == st.Uid:
		granted = (mode >> 6) & 0o7
	case uint32(gid) == st.Gid:
		granted = (mode >> 3) & 0o7
	default:
		granted = mode & 0o7
	}
	return (granted & need) == need
}

func getfaclAllows(ctx context.Context, path string, uid int, needWrite bool) bool {
	bin, err := exec.LookPath("getfacl")
	if err != nil {
		return false
	}
	out, err := exec.CommandContext(ctx, bin, "-cp", path).Output()
	if err != nil {
		return false
	}
	prefix := "user:" + strconv.Itoa(uid) + ":"
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, prefix) {
			perms := strings.TrimPrefix(line, prefix)
			if strings.Contains(perms, "r") && (!needWrite || strings.Contains(perms, "w")) {
				return true
			}
		}
	}
	return false
}

func sameCleanPath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func isWithinRoot(root, candidate string) bool {
	if sameCleanPath(root, candidate) {
		return true
	}
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
