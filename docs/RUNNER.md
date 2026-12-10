# Runner image

`sandbox/runner/Dockerfile` builds `gw-runner:dev` from the Node 22 Bookworm slim image, pinned to `sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070`. It installs Git, CA certificates, and the pinned Codex, Claude Code, and Google Antigravity CLIs. The build selects the matching official Antigravity Linux archive for `amd64` or `arm64` and checks its SHA-512 before installing it. The image runs as `agent` (UID/GID 1000, home `/home/agent`) and has no entrypoint or default command; the runner supplies the command.

The image contains no credentials or auth files and does not copy anything from the host. Each CLI is ready for its own account login in increment 2.

## CLI configuration directories

- Codex: `${CODEX_HOME:-/home/agent/.codex}` (`CODEX_HOME` overrides the default).
- Claude Code: `${CLAUDE_CONFIG_DIR:-/home/agent/.claude}` (`CLAUDE_CONFIG_DIR` overrides the default).
- Antigravity CLI (`agy`): `/home/agent/.gemini/antigravity-cli/` (settings at `settings.json`; other global Antigravity config also lives under `/home/agent/.gemini/`).

Antigravity's Linux install command and default binary location are documented in [Google's CLI setup guide](https://antigravity.google/docs/getting-started/?tab=cli); its [settings guide](https://antigravity.google/docs/settings) documents the settings path.

## Local verification

Built on `linux/arm64` with:

```sh
docker build --pull -t gw-runner:dev -f sandbox/runner/Dockerfile .
```

Ran each command with `--rm --network none`:

```text
$ docker run --rm --network none gw-runner:dev codex --version
codex-cli 0.175.0

$ docker run --rm --network none gw-runner:dev claude --version
2.1.337 (Claude Code)

$ docker run --rm --network none gw-runner:dev agy --version
1.5.27

$ docker run --rm --network none gw-runner:dev id
uid=1000(agent) gid=1000(agent) groups=1000(agent)
```

Image size: `934,160,355` bytes (about `891 MiB`). Local image ID/digest: `sha256:c84a531cf405eba40f4abbf6a2e5834ff77fc7f0c4f21c2c9f6d69fbac021cfd`.
