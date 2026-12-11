# Custom CLI agents

The `custom` engine runs an operator-supplied CLI inside the same hardened task container as the
built-in agents. It exists so a new CLI agent can be added without changing gateway code.

## When to use it

Choose `custom` when the agent:

- takes its task on stdin or as an argument,
- prints either plain text or JSON/JSONL containing the final answer, and
- can be authenticated with an environment variable or its own state files.

ACP agents and agents that need a private protocol are not supported by this adapter; the built-in
engines remain the preferred path for Codex, Claude Code and Antigravity.

## Account configuration

Create an account with `engine: "custom"` and a `config` object:

```json
{
  "command": ["my-agent", "run", "--json"],
  "input": "stdin",
  "output": "json",
  "text_path": "result.text",
  "delta_path": "delta",
  "session_id_path": "result.session_id",
  "usage_input_path": "usage.input_tokens",
  "usage_output_path": "usage.output_tokens",
  "resume_command": ["my-agent", "run", "--json", "--resume", "{session_id}"],
  "env": {"MY_AGENT_HOME": "{state}"},
  "api_key_env": "MY_AGENT_API_KEY",
  "network": "agent",
  "state_paths": [".config/my-agent/auth.json"],
  "login_command": ["my-agent", "login", "--state", "{state}"],
  "logout_command": ["my-agent", "logout"],
  "health_command": ["my-agent", "status"],
  "auth_exit_codes": [3],
  "rate_limit_exit_codes": [4]
}
```

```sh
curl -fsS -X POST http://localhost:8080/admin/v1/accounts \
  -H "Authorization: Bearer $GW_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"my-agent","engine":"custom","auth_method":"api_key","enabled":true,"max_concurrency":1,
       "config":{"command":["my-agent","run","--json"],"output":"json","api_key_env":"MY_AGENT_API_KEY"}}'
```

Set the key with the normal credentials endpoint:

```sh
curl -fsS -X POST http://localhost:8080/admin/v1/accounts/$ID/credentials \
  -H "Authorization: Bearer $GW_TOKEN" -H "Content-Type: application/json" \
  -d '{"api_key":"sk-..."}'
```

Point a profile target at the account with `"engine":"custom"` and any `"model"` label you want
(the label is opaque; it is substituted into `{model}` when the command uses that placeholder).

## Fields

| Field | Required | Meaning |
| --- | --- | --- |
| `command` | yes | argv array. Never run through a shell. Supports the placeholders below. |
| `input` | no | `stdin` (default) writes the task to stdin; `arg` appends it as the last argument unless `{instructions}` appears in `command`. |
| `output` | no | `text` (default), `json` (one object) or `jsonl` (one object per line). |
| `text_path` | no | Dotted path to the answer. Default `text`. |
| `delta_path` | no | Dotted path to a streaming delta in JSONL output; emitted as `delta` events while the final answer comes from `text_path`. |
| `session_id_path` | no | Dotted path to a session id for multi-turn resume. |
| `resume_command` | no | argv for a later turn. Must contain `{session_id}`; requires `session_id_path`. |
| `usage_input_path`, `usage_output_path` | no | Dotted paths to token counts. Without them, `usage.input_tokens` / `usage.output_tokens` are tried. |
| `env` | no | Extra environment. `{state}` expands to `/state`. HOME defaults to `/state` unless set here. |
| `api_key_env` | no | Name of the environment variable that receives the stored API key. Required when `auth_method` is `api_key`; forbidden for `auth_method: none`. |
| `state_paths` | no | Relative files copied from the account volume into the run and back (symlink-safe, files only, at most 16). Use this for a CLI's own auth/config file. |
| `network` | no | `none` (default) or `agent` (`GW_AGENT_NETWORK`, default `gw-agents`). `auth_method: api_key` always gets the agent network. |
| `login_command` | no | Interactive sign-in argv for `auth_method: subscription`; runs in the account volume with a TTY, agent network and `/state` home. Supports `{state}`. |
| `logout_command` | no | Runs on sign-out for a custom subscription account. Without it, sign-out only marks the account unknown. |
| `health_command` | no | Runs on account test and after successful sign-in; exit 0 means healthy. Without it, custom accounts are marked configured/up without a probe. |
| `auth_exit_codes`, `rate_limit_exit_codes` | no | Exit codes that should trigger account fallback/cooldown instead of a plain engine failure. |

## Placeholders

`{model}`, `{effort}`, `{speed}`, `{instructions}`, `{output_schema}`, `{state}`, `{session_id}`. Placeholders
are substituted inside argv elements; an element is never split.

## Output examples

Plain text:

```text
The final answer on stdout.
```

JSON:

```json
{"result": {"text": "The answer", "session_id": "abc"}, "usage": {"input_tokens": 120, "output_tokens": 45}}
```

JSONL: each line is an object; the last object with `text_path` wins, and the parsed answer is
streamed as `message` events as lines arrive. Invalid JSON/JSONL fails the task.

## Authentication

- `auth_method: "subscription"` requires `login_command`; the normal admin login flow runs it
  interactively (`/admin/v1/accounts/{id}/login`), captures the URL/code it prints, and accepts
  typed input. Sign-in state stays in the account volume. List the files the CLI writes under
  `state_paths` so each task receives a copy.
- `auth_method: "api_key"` requires `api_key_env`; the stored key is injected only into that
  variable for each run.
- `auth_method: "none"` is for CLIs that need no credential or read one from `env`/`state_paths`.

The account test button runs `health_command` (when set) in the account volume with the agent
network and updates `health`/`health_detail`; sign-out runs `logout_command`.

## Multi-turn sessions

When `session_id_path` and `resume_command` are configured, the gateway stores the session id on
the gateway session and uses `resume_command` on later turns. The CLI keeps its own conversation
state; `state_paths` persists its auth/config files between runs.

## Bringing the CLI binary

The command must exist inside the runner image. Either build a runner image that contains it
(`GW_RUNNER_IMAGE`) or place Linux binaries in `GW_CLI_DIR`; the directory is mounted read-only at
`/opt/gw/cli`, so a command can be `["/opt/gw/cli/myagent", "run"]`. The directory must be on the
Docker host; it is never executed on the gateway host.

## Limits and safety

- Runs as UID 1000 in the standard container: read-only root, no capabilities, no-new-privileges,
  workspace mounted according to the task's workspace flags, `/out` artifacts.
- `command`, `env`, and places where secrets appear are trusted **admin** configuration. There is
  no shell, so task text cannot inject commands.
- The custom engine ignores the Codex/Claude profile policy (`sandbox`, `allowed_tools`); the
  container is the isolation boundary. Use `network: "none"` for agents that do not need the
  internet.
- Health testing marks `api_key` accounts healthy when a key is stored and `none` accounts as
  configured; there is no vendor probe for an unknown CLI.
