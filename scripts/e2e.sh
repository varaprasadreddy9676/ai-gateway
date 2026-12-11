#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
# Keep the test stack in its own Compose project so `down -v` cannot remove a running gateway.
export COMPOSE_PROJECT_NAME=${COMPOSE_PROJECT_NAME:-ai-gateway-e2e}
export GW_RUNNER_IMAGE=${GW_RUNNER_IMAGE:-ai-gateway-fakecli:local}
"$root/scripts/init-admin-token.sh"
cd "$root/deploy/compose"
cleanup() { docker compose down -v; }
trap cleanup EXIT INT TERM
docker compose up -d --build --wait
admin_token=$(cat ./secrets/admin-token)
base=${GW_E2E_URL:-http://127.0.0.1:8080}
admin() { curl --fail-with-body -sS -H "Authorization: Bearer $admin_token" -H 'Content-Type: application/json' "$@"; }

account=$(admin -X POST "$base/admin/v1/accounts" -d '{"name":"e2e-codex","engine":"codex","auth_method":"subscription"}')
account_id=$(printf '%s' "$account" | jq -r .id)
app=$(admin -X POST "$base/admin/v1/applications" -d '{"name":"e2e-app"}')
app_id=$(printf '%s' "$app" | jq -r .id)
key_result=$(admin -X POST "$base/admin/v1/applications/$app_id/keys" -d '{}')
key=$(printf '%s' "$key_result" | jq -r .key)
admin -X PUT "$base/admin/v1/applications/$app_id/accounts" -d "[\"$account_id\"]" >/dev/null
admin -X POST "$base/admin/v1/profiles" -d '{"name":"e2e-chat","kind":"agent","capability":"chat","targets":[{"engine":"codex","model":"fake"}]}' >/dev/null
task=$(curl --fail-with-body -sS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' -d '{"profile":"e2e-chat","input":{"instructions":"say e2e-ok"}}' "$base/v1/tasks?wait=120")
printf '%s' "$task" | jq -e '(.status == "succeeded") or (.result != null)' >/dev/null
chat=$(curl --fail-with-body -sS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' -d '{"model":"e2e-chat","messages":[{"role":"user","content":"say e2e-ok"}]}' "$base/v1/chat/completions")
printf '%s' "$chat" | jq -e '.choices[0].message.content | length > 0' >/dev/null
# Uploaded file used as task input (needs the shared files volume in Compose).
upload_dir=$(mktemp -d)
printf 'e2e-file-ok' > "$upload_dir/note.txt"
file_id=$(curl --fail-with-body -sS -H "Authorization: Bearer $key" -F "file=@$upload_dir/note.txt" "$base/v1/files" | jq -r 'if type=="array" then .[0].id else (.data // .files // [.])[0].id end')
rm -rf "$upload_dir"
file_task=$(curl --fail-with-body -sS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' -d "{\"profile\":\"e2e-chat\",\"input\":{\"instructions\":\"READ_FILE note.txt WRITE_OUT\",\"file_ids\":[\"$file_id\"]}}" "$base/v1/tasks?wait=120")
printf '%s' "$file_task" | jq -e '.result.text | contains("e2e-file-ok")' >/dev/null
# The artifact the task wrote (worker stores it, API server serves it).
file_task_id=$(printf '%s' "$file_task" | jq -r .id)
artifact_id=$(curl --fail-with-body -sS -H "Authorization: Bearer $key" "$base/v1/tasks/$file_task_id/artifacts" | jq -r 'if type=="array" then .[0].id else (.data // .artifacts)[0].id end')
curl --fail-with-body -sS -H "Authorization: Bearer $key" "$base/v1/files/$artifact_id/content" | grep -q 'fake artifact'
printf 'e2e passed\n'
