package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkTreeIsPinnedAgainstReplacementAndSkipsStaging(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "view")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "d"), 0o755))
	must(os.MkdirAll(filepath.Join(src, ".staging"), 0o700))
	must(os.WriteFile(filepath.Join(src, "d", "a.txt"), []byte("v1"), 0o644))
	must(os.WriteFile(filepath.Join(src, ".staging", "secret"), []byte("x"), 0o600))
	files, bytes, err := LinkTree(src, dst)
	if err != nil || files != 1 || bytes != 2 {
		t.Fatalf("link: %d %d %v", files, bytes, err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".staging")); !os.IsNotExist(err) {
		t.Fatal("staging data leaked into the view")
	}
	// The gateway replaces files by rename; the view must keep the old inode.
	must(os.WriteFile(filepath.Join(src, "d", "new"), []byte("v2"), 0o644))
	must(os.Rename(filepath.Join(src, "d", "new"), filepath.Join(src, "d", "a.txt")))
	got, _ := os.ReadFile(filepath.Join(dst, "d", "a.txt"))
	if string(got) != "v1" {
		t.Fatalf("view changed to %q", got)
	}
	// A symlink is refused, not followed.
	must(os.Symlink("/etc/passwd", filepath.Join(src, "link")))
	if _, _, err := LinkTree(src, filepath.Join(t.TempDir(), "v2")); err == nil {
		t.Fatal("symlink accepted")
	}
}
