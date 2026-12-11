# Getting started

This guide takes a fresh clone to a working request through the console or the API.

## What you need

- Docker Engine or Docker Desktop with Compose v2.
- `curl` and `openssl`.
- A supported account: a Codex or Claude Code subscription you may use, an OpenAI-compatible API key, or a custom CLI you can run in the runner container.
- Node.js 22.12+ only if you build the console or run frontend tests outside Docker. The Compose build already builds the console.

## 1. Start the stack

From the repository root:

```sh
./scripts/init-admin-token.sh
docker compose -f deploy/compose/compose.yaml up -d --build --wait
```

This creates `deploy/compose/secrets/admin-token` and `master-key`, builds the gateway, worker, runner image and a fake CLI image for tests, and starts PostgreSQL.

Check it:

```sh
curl -fsS http://localhost:8080/healthz
curl -fsS http://localhost:8080/readyz
cat deploy/compose/secrets/admin-token
```

Open <http://localhost:8080/console/> and paste that token. The console is the primary control plane: accounts, applications, keys, profiles, sessions, tasks, logs, budgets and runtime settings are all there.

## 2. Connect an account

In **Accounts → Connect account**:

- **Codex or Claude Code, subscription:** choose the engine, keep `subscription`, and finish the device/browser sign-in. The CLI's own files stay in the account's volume.
- **Codex or Claude Code, API key:** choose `api_key` and paste the key. The worker injects it as `OPENAI_API_KEY` or `ANTHROPIC_API_KEY`.
- **OpenAI/Anthropic/Gemini/OpenAI-compatible:** choose the engine and API key. These need the optional model stack (step 6) unless you use the direct image/transcription endpoints.
- **Custom CLI:** choose `custom` and provide its command/output config; see [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md).

After sign-in, use **Test connection** and **Refresh models** on the account. The profile editor only offers models present in the catalog.

## 3. Create an application and key

**Applications → New application**. Set application limits if you want them (in-flight cap, priority, monthly budget). Then open the application:

1. **Keys → Issue key** (optionally set its requests-per-minute limit) and copy the `gwk_...` value once.
2. **Accounts** → allow the account you connected.
3. **Webhooks** (optional) → URL and signing secret.

## 4. Create a profile

**Profiles → New profile**:

- `kind`: `agent` for a CLI agent, `model` for chat/embeddings.
- Add a target: the account (or leave it unpinned), engine, model, effort and speed.
- The first target is tried first; later targets are fallback accounts.

An agent profile is used by `/v1/tasks` and can be used by `/v1/chat/completions`. A model profile is used by `/v1/chat/completions`, embeddings, images and transcription (where supported).

## 5. Make a request

Use **Playground** in the console for a click-through test. Or use the app key from step 3:

```sh
export APP_KEY=gwk_...
export PROFILE=my-profile

# Agent task
curl -fsS -X POST http://localhost:8080/v1/tasks?wait=120 \
  -H "Authorization: Bearer $APP_KEY" -H 'Content-Type: application/json' \
  -d '{"profile":"'"$PROFILE"'","input":{"instructions":"Summarize this repository in three bullets."}}'

# Chat-completion shape (agent or model profile)
curl -fsS -X POST http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer $APP_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"'"$PROFILE"'","messages":[{"role":"user","content":"Hello"}]}'
```

Sessions, files, artifacts, streaming and errors are covered in [API.md](API.md).

## 6. Optional: model APIs through Bifrost

The default Compose stack runs CLI agents only. To use OpenAI/Anthropic/Gemini/Ollama/OpenAI-compatible accounts for chat and embeddings, start the model stack:

```sh
cd deploy/compose
docker compose -f compose.yaml -f models.yaml up -d --build --wait
```

Then add a model account in the console and refresh its catalog. Details: [MODELS.md](MODELS.md).

Images and transcription are called **directly** against an OpenAI-compatible account's `config.base_url`; they do not require Bifrost.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `/readyz` returns 503 | PostgreSQL or the worker is not ready: `docker compose -f deploy/compose/compose.yaml ps`, then logs. |
| Console returns 401 | Re-enter the token from `deploy/compose/secrets/admin-token`; it is stored per browser tab. |
| Chat returns `no_eligible_account` | The application does not allow the account, or no enabled/healthy account matches the profile target. |
| Chat returns `unsupported_feature` | Tools/structured formats need a model-engine target with Bifrost. |
| Model chat returns 503 / no models | Start with `-f models.yaml` and check the Bifrost container. |
| CLI task fails with login required | Reconnect the account; sign-in state expires or was cleared. |
| Custom CLI cannot be found | Put the binary in the runner image or set `GW_CLI_DIR` (mounted at `/opt/gw/cli`); see [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md). |
| Worker starts but tasks stay queued | Check `docker compose logs gw-worker`; the worker needs the Docker socket and a supported runner image. |

## Stop and reset

```sh
docker compose -f deploy/compose/compose.yaml down
# remove the database and uploaded files too:
docker compose -f deploy/compose/compose.yaml down -v
```

The admin token and master key stay under `deploy/compose/secrets/`; delete them only if you intend to lose encrypted account credentials.
