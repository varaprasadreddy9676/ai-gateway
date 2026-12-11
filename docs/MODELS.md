# Model engines through Bifrost

Model engines are optional. The default compose stack runs the gateway and CLI agents without Bifrost. To enable model APIs, from `deploy/compose` run:

```sh
docker compose -f compose.yaml -f models.yaml up --build
```

`models.yaml` adds Bifrost v2.9.0 with a pinned multi-platform image digest and persistent state. The gateway registers each API account as a Bifrost custom provider called `acct-<account-id>`. The gateway calls Bifrost over the compose network; clients never call the Bifrost container directly. Bifrost retries are disabled so account selection and fallback stay in the gateway. Set `GW_BIFROST_TOKEN` in the environment before starting the optional stack to replace the local setup token default.

## Accounts

Supported model engines are `openai`, `anthropic`, `gemini`, `ollama`, and `openai_compatible`. OpenAI, Anthropic, and Gemini accounts use `auth_method: api_key`; set their credential through the admin credentials endpoint so it is encrypted at rest. For CLI engines the key is injected into `OPENAI_API_KEY` (Codex), `ANTHROPIC_API_KEY` (Claude Code) or `GEMINI_API_KEY` (Antigravity); set `config.api_key_env` to override the variable. Ollama and OpenAI-compatible local endpoints use `auth_method: none` and a `config.base_url`; they may also use an API key when the endpoint requires one. Bifrost permits private-network access for these account-specific endpoints so local services such as Ollama are reachable. Accounts may add provider-level headers with `config.extra_headers`; sensitive headers (Authorization, Cookie, Host, X-Api-Key, ...) are rejected. The same headers are used by the direct image and transcription endpoints.

Example local account:

```json
{
  "name": "Local Ollama",
  "engine": "ollama",
  "auth_method": "none",
  "config": {"base_url": "http://host.docker.internal:11434"},
  "max_concurrency": 1
}
```

Example mock endpoint account (run `python3 -I test/mockprovider/mock_provider.py --port 18080` on the host):

```json
{
  "name": "Local mock provider",
  "engine": "openai_compatible",
  "auth_method": "none",
  "config": {"base_url": "http://host.docker.internal:18080"},
  "max_concurrency": 1
}
```

Create accounts with `POST /admin/v1/accounts`; set a keyed account credential with `POST /admin/v1/accounts/{id}/credentials` and body `{"api_key":"..."}`. On account create, update, credential change, or delete, the gateway synchronizes the matching provider config with Bifrost. Provider credentials are account-specific.

## Profiles and API

Profiles keep their existing ordered `targets` list. Model targets use the engine name and upstream model ID, such as `{"engine":"ollama","model":"qwen3:8b"}` or `{"engine":"openai_compatible","model":"mock-ok"}`. The application must be allowed to use the account. Profiles can mix model and agent targets; a retryable model failure cools that account and allows the task router to continue to the next eligible target. Streaming fallback stops once any response content has been sent.

### Prompt caching

Bifrost can inject provider prompt-cache breakpoints and translate caller-supplied markers. The
gateway forwards both sides:

- **Provider auto-injection.** Put a `prompt_cache` block in the account's `config` and it is sent
  to Bifrost when the account is created or updated:

  ```json
  {"name": "Claude", "engine": "anthropic", "auth_method": "api_key",
   "config": {"prompt_cache": {"auto_inject": true, "ttl": "1h"}}}
  ```

  `cache_control_injection_points` (for example `[{"location":"message","role":"system"},
  {"location":"message","role":"user","index":-1}]`) is forwarded unchanged. It is off by
  default; Bifrost only injects for models that support explicit caching.
- **Caller markers.** A message `content` may be a string or an array of content blocks. Blocks
  such as `{"type":"text","text":"...","cache_control":{"type":"ephemeral"}}` are passed through
  unchanged, and caller markers always win over auto-injection.
- **Per-request override.** Send `x-bf-prompt-cache-auto-inject: true|false` to flip auto-injection
  for one request (only when the provider has a `prompt_cache` block configured).
- **Verification.** Responses carry `usage.prompt_tokens_details.cached_read_tokens` and
  `cached_write_tokens`. The first turn usually reports a write; later turns report reads. Agent
  CLI targets are not part of Bifrost's caching path; they manage their own context.

OpenAI-compatible request options are forwarded to Bifrost for model targets: `tools`, `tool_choice`, `parallel_tool_calls`, `response_format`, `temperature`, `top_p`, `stop`, `seed` and `stream_options`. Tool calls come back in `message.tool_calls` (or streamed `delta.tool_calls`) with `finish_reason: "tool_calls"`. These features require a model-engine target; an agent-only profile returns `400 unsupported_feature`.

Use the profile name as the OpenAI-compatible `model` value:

```sh
curl http://localhost:8080/v1/chat/completions \
  -H 'Authorization: Bearer gwk_...' -H 'Content-Type: application/json' \
  -d '{"model":"chat-fast","messages":[{"role":"user","content":"Hello"}]}'

curl http://localhost:8080/v1/embeddings \
  -H 'Authorization: Bearer gwk_...' -H 'Content-Type: application/json' \
  -d '{"model":"embeddings","input":"sample text"}'
```

The gateway returns `model_unavailable` for model-only profiles when Bifrost is not configured. Agent requests continue to use the existing task queue and worker.
