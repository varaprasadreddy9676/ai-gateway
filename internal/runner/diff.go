package runner

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxDiffFileBytes = 4 << 20
	maxDiffTotal     = 20 << 20
)

type fileChange struct {
	path   string
	status byte // 'A' added, 'M' modified, 'D' deleted
}

// WriteWorkspaceDiff compares a workspace copy with its source and writes changes.txt (status
// and path) and changes.diff (a unified diff for text files) into outDir. .git entries are
// ignored. The diff is path-based and does not need a diff binary in the runner image.
func WriteWorkspaceDiff(source, copyDir, outDir string) error {
	changes, err := compareWorkspaces(source, copyDir)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	var list strings.Builder
	var diff strings.Builder
	for _, change := range changes {
		fmt.Fprintf(&list, "%c\t%s\n", change.status, change.path)
		if diff.Len() >= maxDiffTotal {
			continue
		}
		oldData, newData, readErr := changeContents(source, copyDir, change)
		if readErr != nil {
			fmt.Fprintf(&diff, "File %s changed (%c): %v\n", change.path, change.status, readErr)
			continue
		}
		diff.WriteString(unifiedDiff(change, oldData, newData))
	}
	if list.Len() > 0 {
		if err := os.WriteFile(filepath.Join(outDir, "changes.txt"), []byte(list.String()), 0644); err != nil {
			return err
		}
	}
	if diff.Len() > 0 {
		body := diff.String()
		if len(body) > maxDiffTotal {
			body = body[:maxDiffTotal] + "\n[diff truncated]\n"
		}
		if err := os.WriteFile(filepath.Join(outDir, "changes.diff"), []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

func compareWorkspaces(source, copyDir string) ([]fileChange, error) {
	inCopy := map[string]os.FileInfo{}
	if err := walkTree(copyDir, func(rel string, info os.FileInfo) {
		inCopy[rel] = info
	}); err != nil {
		return nil, err
	}
	inSource := map[string]os.FileInfo{}
	if err := walkTree(source, func(rel string, info os.FileInfo) {
		inSource[rel] = info
	}); err != nil {
		return nil, err
	}
	var changes []fileChange
	for rel, copied := range inCopy {
		original, ok := inSource[rel]
		switch {
		case !ok:
			changes = append(changes, fileChange{rel, 'A'})
		case changed(original, copied, filepath.Join(source, rel), filepath.Join(copyDir, rel)):
			changes = append(changes, fileChange{rel, 'M'})
		}
	}
	for rel := range inSource {
		if _, ok := inCopy[rel]; !ok {
			changes = append(changes, fileChange{rel, 'D'})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].path < changes[j].path })
	return changes, nil
}

func walkTree(root string, visit func(rel string, info os.FileInfo)) error {
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		visit(filepath.ToSlash(rel), info)
		return nil
	})
}

func changed(original, copied os.FileInfo, originalPath, copiedPath string) bool {
	originalLink, copiedLink := original.Mode()&os.ModeSymlink != 0, copied.Mode()&os.ModeSymlink != 0
	if originalLink || copiedLink {
		if originalLink != copiedLink {
			return true
		}
		a, _ := os.Readlink(originalPath)
		b, _ := os.Readlink(copiedPath)
		return a != b
	}
	if !original.Mode().IsRegular() || !copied.Mode().IsRegular() {
		return original.Mode() != copied.Mode()
	}
	if original.Size() != copied.Size() {
		return true
	}
	equal, err := filesEqual(originalPath, copiedPath)
	return err != nil || !equal
}

func filesEqual(a, b string) (bool, error) {
	left, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer left.Close()
	right, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer right.Close()
	leftBuf, rightBuf := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		ln, lerr := left.Read(leftBuf)
		rn, rerr := right.Read(rightBuf)
		if ln != rn || !bytes.Equal(leftBuf[:ln], rightBuf[:rn]) {
			return false, nil
		}
		if lerr == io.EOF || rerr == io.EOF {
			return lerr == rerr, nil
		}
		if lerr != nil {
			return false, lerr
		}
		if rerr != nil {
			return false, rerr
		}
	}
}

func changeContents(source, copyDir string, change fileChange) ([]byte, []byte, error) {
	files := map[byte]string{}
	if change.status != 'A' {
		files['o'] = filepath.Join(source, filepath.FromSlash(change.path))
	}
	if change.status != 'D' {
		files['n'] = filepath.Join(copyDir, filepath.FromSlash(change.path))
	}
	for _, path := range files {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, fmt.Errorf("symlink changed")
		}
	}
	var oldData, newData []byte
	if path, ok := files['o']; ok {
		data, err := readCapped(path)
		if err != nil {
			return nil, nil, err
		}
		oldData = data
	}
	if path, ok := files['n']; ok {
		data, err := readCapped(path)
		if err != nil {
			return nil, nil, err
		}
		newData = data
	}
	return oldData, newData, nil
}

func readCapped(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDiffFileBytes+1))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func unifiedDiff(change fileChange, oldData, newData []byte) string {
	var b strings.Builder
	oldLabel, newLabel := "a/"+change.path, "b/"+change.path
	if change.status == 'A' {
		oldLabel = "/dev/null"
	}
	if change.status == 'D' {
		newLabel = "/dev/null"
	}
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldLabel, newLabel)
	if len(oldData) > maxDiffFileBytes || len(newData) > maxDiffFileBytes {
		fmt.Fprintf(&b, "File %s changed (diff omitted: larger than %d bytes)\n", change.path, maxDiffFileBytes)
		return b.String()
	}
	if isBinary(oldData) || isBinary(newData) {
		fmt.Fprintf(&b, "Binary files %s and %s differ\n", oldLabel, newLabel)
		return b.String()
	}
	oldLines, newLines := splitLines(oldData), splitLines(newData)
	fmt.Fprintf(&b, "@@ -1,%d +1,%d @@\n", len(oldLines), len(newLines))
	for _, line := range oldLines {
		b.WriteString("-")
		b.WriteString(line)
		b.WriteString("\n")
	}
	for _, line := range newLines {
		b.WriteString("+")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}
