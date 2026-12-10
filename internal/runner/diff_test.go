package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteWorkspaceDiff(t *testing.T) {
	source, copyDir, outDir := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(root, name, body string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(source, "same.txt", "same\n")
	write(copyDir, "same.txt", "same\n")
	write(source, "edit.txt", "old line\n")
	write(copyDir, "edit.txt", "new line\n")
	write(copyDir, "added.txt", "added\n")
	write(source, "gone.txt", "gone\n")
	write(source, "binary.bin", "\x00old")
	write(copyDir, "binary.bin", "\x00new")
	write(source, ".git/config", "a")
	write(copyDir, ".git/config", "b")

	if err := WriteWorkspaceDiff(source, copyDir, outDir); err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadFile(filepath.Join(outDir, "changes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"M\tedit.txt", "A\tadded.txt", "D\tgone.txt", "M\tbinary.bin"} {
		if !strings.Contains(string(list), want) {
			t.Fatalf("changes.txt missing %q:\n%s", want, list)
		}
	}
	if strings.Contains(string(list), "same.txt") || strings.Contains(string(list), ".git") {
		t.Fatalf("changes.txt lists unchanged or ignored files:\n%s", list)
	}
	diff, err := os.ReadFile(filepath.Join(outDir, "changes.diff"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--- a/edit.txt", "+new line", "--- /dev/null", "+++ b/added.txt", "Binary files"} {
		if !strings.Contains(string(diff), want) {
			t.Fatalf("changes.diff missing %q:\n%s", want, diff)
		}
	}
}

func TestWriteWorkspaceDiffNoChanges(t *testing.T) {
	source, copyDir, outDir := t.TempDir(), t.TempDir(), t.TempDir()
	for _, root := range []string{source, copyDir} {
		if err := os.WriteFile(filepath.Join(root, "same.txt"), []byte("same"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteWorkspaceDiff(source, copyDir, outDir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"changes.txt", "changes.diff"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s written with no changes", name)
		}
	}
}
