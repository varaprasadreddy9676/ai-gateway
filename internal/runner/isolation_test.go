package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/mount"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

func TestIsolation(t *testing.T) {
	for _, mode := range []string{IsolatedRead, IsolatedCopy, IsolatedBuild} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			src := t.TempDir()
			rev := strings.Repeat("b", 40)
			for _, path := range []string{".git/HEAD", "a/.codex/config.toml", "AGENTS.md", ".mcp.json", "source.go"} {
				file := filepath.Join(src, path)
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(rev), 0444); err != nil {
					t.Fatal(err)
				}
			}
			if verifySource(src, strings.Repeat("a", 40)) == nil {
				t.Fatal("wrong revision accepted")
			}
			req := Request{WorkspaceMode: mode, SourceRevision: rev, Engine: "codex"}
			mounts, err := isolate(req, t.TempDir(), src, []mount.Mount{{}})
			if err != nil {
				t.Fatal(err)
			}
			if mounts[0].Source == src || mounts[1].Source != src || !mounts[1].ReadOnly || mounts[1].Target != "/source" {
				t.Fatal(mounts)
			}
			args, err := isolatedCommand(req, []string{"codex", "exec", "-"})
			if err != nil || strings.Contains(strings.Join(args, " "), "--trust") || args[len(args)-1] != "-" {
				t.Fatal(args, err)
			}
			if mode == IsolatedRead {
				if len(mounts) != 2 {
					t.Fatal(mounts)
				}
				return
			}
			copyDir := mounts[2].Source
			for _, name := range []string{".git", "a/.codex", "AGENTS.md", ".mcp.json"} {
				if _, err := os.Stat(filepath.Join(copyDir, name)); !os.IsNotExist(err) {
					t.Fatal(name)
				}
			}
			if err := os.WriteFile(filepath.Join(copyDir, "source.go"), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(filepath.Join(src, "source.go")); string(b) != rev {
				t.Fatal("source modified")
			}
			if err := os.Symlink("/outside", filepath.Join(src, "external")); err != nil {
				t.Fatal(err)
			}
			if err := copyWorkspace(src, t.TempDir(), true); err == nil {
				t.Fatal("external link accepted")
			}
		})
	}
}
func TestIsolationContract(t *testing.T) {
	if ValidateMode(IsolatedRead, "repo", "", "", false, false) != nil {
		t.Fatal("valid mode rejected")
	}
	for _, mode := range []string{"unknown", "none", IsolatedRead} {
		if ValidateMode(mode, "repo", "", "session", false, false) == nil || ValidateMode(mode, "repo", "", "", true, false) == nil {
			t.Fatal("unsafe combination")
		}
	}
	raw := []byte(`{"type":"object","properties":{"queries":{"type":"array"}},"additionalProperties":false}`)
	var schema any
	_ = json.Unmarshal(raw, &schema)
	if strictObject(schema, "root") == nil {
		t.Fatal("missing required accepted")
	}
	if _, err := compileSchema(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := compileSchema([]byte(`{"$ref":"https://invalid.example/schema"}`)); err == nil {
		t.Fatal("remote schema allowed")
	}
	failure := exitFailure("codex", 1, "warning: untrusted", engines.NewFailure("codex", `{"error":{"message":"Invalid schema: missing line"}}`))
	if failure.Kind != engines.FailureInvalidRequest || !strings.Contains(failure.Message, "missing line") {
		t.Fatal(failure)
	}
	if !strings.Contains(exitFailure("codex", 1, "", nil).Message, "no diagnostic") {
		t.Fatal("empty exit")
	}
}
