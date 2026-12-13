package runner

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

const defaultWorkspaceCopyMaxBytes = 2 << 30

// CopyWorkspace copies a workspace into a disposable directory for a writable run. Directories
// become 0777 and files keep their execute bits but become writable by the sandbox user, because
// the copy is owned by the worker and the agent runs as UID 1000. Symlinks are recreated as
// symlinks; devices, sockets and fifos are skipped. It never follows a symlink.
func CopyWorkspace(src, dst string) error {
	return copyWorkspace(src, dst, false)
}

func copyWorkspace(src, dst string, isolated bool) error {
	limit := workspaceCopyMaxBytes()
	var total int64
	if err := os.MkdirAll(dst, 0777); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if isolated && rel != "." && skipProjectFile(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			if err = os.MkdirAll(target, 0777); err != nil {
				return err
			}
			return os.Chmod(target, 0777)
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if isolated {
				resolved := filepath.Clean(filepath.Join(filepath.Dir(rel), link))
				if filepath.IsAbs(link) || !filepath.IsLocal(resolved) {
					return fmt.Errorf("copy contains an external symlink")
				}
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			total += info.Size()
			if total > limit {
				return fmt.Errorf("workspace copy exceeds %d bytes", limit)
			}
			return copyFile(path, target, info.Mode().Perm()|0666)
		default:
			// Sockets, fifos and devices have no place in a workspace copy.
			return nil
		}
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Chmod(dst, mode)
}

func workspaceCopyMaxBytes() int64 {
	if raw := os.Getenv("GW_WORKSPACE_COPY_MAX_BYTES"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return defaultWorkspaceCopyMaxBytes
}
