package runner

import (
	"errors"
	"fmt"
	"github.com/docker/docker/api/types/mount"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	IsolatedRead  = "isolated_readonly"
	IsolatedCopy  = "isolated_copy"
	IsolatedBuild = "isolated_build"
)

var revisionPattern = regexp.MustCompile("^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$")

// Explicit modes never inherit a session's workspace or its trust decisions.
func ValidateMode(mode, workspace, revision, session string, write, copyWorkspace bool) error {
	if mode == "" && revision == "" {
		return nil
	}
	if session != "" || write || copyWorkspace {
		return errors.New("workspace_mode cannot be combined with a session or legacy workspace flags")
	}
	if revision != "" && !revisionPattern.MatchString(revision) {
		return errors.New("source_revision must be a full commit ID")
	}
	switch mode {
	case "none":
		if workspace != "" || revision != "" {
			return errors.New("none does not accept a workspace or revision")
		}
	case "direct_write", IsolatedRead, IsolatedCopy, IsolatedBuild:
		if workspace == "" {
			return errors.New("workspace_mode requires a workspace")
		}
	default:
		return errors.New("unsupported workspace_mode")
	}
	return nil
}

func Isolated(mode string) bool {
	return mode == IsolatedRead || mode == IsolatedCopy || mode == IsolatedBuild
}

// The source is evidence. Start outside its project hierarchy, even in copy mode.
// Never interpret a branch's project settings as gateway configuration.
func isolate(req Request, base, source string, mounts []mount.Mount) ([]mount.Mount, error) {
	if !Isolated(req.WorkspaceMode) || source == "" || req.WorkspaceWritable || req.WorkspaceCopy || req.ResumeSessionID != "" {
		return nil, errors.New("incompatible isolated workspace request")
	}
	if req.SourceRevision != "" {
		if err := verifySource(source, req.SourceRevision); err != nil {
			return nil, err
		}
	}
	work := filepath.Join(base, "agent-work")
	if err := os.Mkdir(work, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(work, 0777); err != nil {
		return nil, err
	}
	mounts[0] = mount.Mount{Type: mount.TypeBind, Source: work, Target: "/workspace"}
	mounts = append(mounts, mount.Mount{Type: mount.TypeBind, Source: source, Target: "/source", ReadOnly: true})
	if req.WorkspaceMode != IsolatedRead {
		dir := filepath.Join(base, "worktree")
		if err := copyWorkspace(source, dir, true); err != nil {
			return nil, fmt.Errorf("prepare isolated copy: %w", err)
		}
		mounts = append(mounts, mount.Mount{Type: mount.TypeBind, Source: dir, Target: "/worktree"})
	}
	return mounts, nil
}

func skipProjectFile(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".codex", ".agents", ".claude", ".mcp.json", "agents.md", "agents.override.md", "claude.md":
		return true
	}
	return false
}

func isolatedCommand(req Request, args []string) ([]string, error) {
	switch req.Engine {
	case "codex":
		return append([]string{"codex", "exec", "--ephemeral", "--ignore-user-config"}, args[2:]...), nil
	case "claude_code":
		return append([]string{"claude", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "user"}, args[1:]...), nil
	default:
		return nil, errors.New("engine does not support workspace isolation")
	}
}

// blockProjectConfig stops Claude Code from loading settings, hooks or MCP servers that a checkout
// or an uploaded file places in the working directory. GW_ALLOW_PROJECT_CONFIG=true restores them
// for operators who trust every workspace they allow. Codex ignores project config in directories
// it has not been told to trust, and the gateway never records that trust.
func blockProjectConfig(engine string, args []string) []string {
	if engine != "claude_code" || len(args) == 0 || strings.EqualFold(os.Getenv("GW_ALLOW_PROJECT_CONFIG"), "true") {
		return args
	}
	return append([]string{args[0], "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "user"}, args[1:]...)
}

// The caller supplies a sanitized checkout, pinned by detached HEAD. Do not invoke repository code.
func verifySource(dir, revision string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(".git/HEAD")
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("source revision unavailable: detached HEAD required")
	}
	file, err := root.Open(".git/HEAD")
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 128))
	if err != nil || !revisionPattern.MatchString(revision) || !strings.EqualFold(strings.TrimSpace(string(data)), revision) {
		return errors.New("source revision mismatch")
	}
	return nil
}
