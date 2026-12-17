package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Mount is an extra read-only input directory, exposed to the agent at /mounts/<Alias>.
type Mount struct {
	Alias  string
	Source string
}

// LinkTree builds an immutable view of src at dst out of hard links. Workspace files are only ever
// replaced by rename (never rewritten in place), so a later change to the workspace cannot alter the
// linked inodes: the view stays pinned for the whole run. Staging data is skipped and anything that
// is not a regular file or directory (symlinks, devices) is refused.
func LinkTree(src, dst string) (files int, bytes int64, err error) {
	if err = os.MkdirAll(dst, 0o755); err != nil {
		return
	}
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		if rel == ".staging" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		info, e := d.Info()
		if e != nil {
			return e
		}
		switch {
		case info.IsDir():
			return os.MkdirAll(target, 0o755)
		case info.Mode().IsRegular():
			if e := os.Link(p, target); e != nil {
				return fmt.Errorf("link %s: %w", rel, e)
			}
			files++
			bytes += info.Size()
			return nil
		default:
			return errors.New("unsupported file type in workspace: " + rel)
		}
	})
	return
}
