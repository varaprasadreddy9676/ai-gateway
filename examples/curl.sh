#!/usr/bin/env bash
set -euo pipefail

# Replace placeholders or export GATEWAY_URL / APP_KEY in your environment.
GATEWAY_URL="${GATEWAY_URL:-YOUR_GATEWAY_URL}"
APP_KEY="${APP_KEY:-YOUR_APP_KEY}"

# 1. List usable profiles exposed as OpenAI-style models
curl -fsS \
  -H "Authorization: Bearer ${APP_KEY}" \
  "${GATEWAY_URL}/v1/models"
echo

# 2. OpenAI-compatible chat completion (non-streaming) using profile "chat-fast"
curl -fsS \
  -H "Authorization: Bearer ${APP_KEY}" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "chat-fast",
    "messages": [
      {"role": "system", "content": "Reply concisely."},
      {"role": "user", "content": "Explain what an AI gateway does in one sentence."}
    ],
    "stream": false
  }' \
  "${GATEWAY_URL}/v1/chat/completions"
echo

# 3. OpenAI-compatible chat completion (streaming SSE)
curl -fsS -N \
  -H "Authorization: Bearer ${APP_KEY}" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "chat-fast",
    "messages": [
      {"role": "user", "content": "Count from 1 to 3."}
    ],
    "stream": true
  }' \
  "${GATEWAY_URL}/v1/chat/completions"
echo

# 4. Synchronous task submission with ?wait=60, Idempotency-Key, and inline file
curl -fsS \
  -H "Authorization: Bearer ${APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: example-task-001" \
  -d '{
    "profile": "chat-fast",
    "input": {
      "instructions": "Summarize notes.txt in two bullet points.",
      "files": [
        {"name": "notes.txt", "text": "Gateway routes requests across configured engine accounts."}
      ]
    }
  }' \
  "${GATEWAY_URL}/v1/tasks?wait=60"
echo

# 5. Asynchronous task submission -> poll -> stream SSE events -> cancel
TASK_JSON=$(curl -fsS \
  -H "Authorization: Bearer ${APP_KEY}" \
  -H "Content-Type: application/json" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Review the snippet for potential issues.",
      "files": [
        {"name": "main.py", "text": "print(\"hello\")\n"}
      ]
    }
  }' \
  "${GATEWAY_URL}/v1/tasks")
echo "${TASK_JSON}"

# Extract task id (requires jq) and query status / events / cancel:
# TASK_ID=$(printf '%s' "${TASK_JSON}" | jq -r .id)
# curl -fsS -H "Authorization: Bearer ${APP_KEY}" "${GATEWAY_URL}/v1/tasks/${TASK_ID}"
# curl -fsS -N -H "Authorization: Bearer ${APP_KEY}" "${GATEWAY_URL}/v1/tasks/${TASK_ID}/events"
# curl -fsS -X DELETE -H "Authorization: Bearer ${APP_KEY}" "${GATEWAY_URL}/v1/tasks/${TASK_ID}"

# 6. Multi-turn session: create -> run task turn -> inspect -> delete
# SESSION_ID=$(curl -fsS \
#   -H "Authorization: Bearer ${APP_KEY}" \
#   -H "Content-Type: application/json" \
#   -d '{"profile":"chat-fast"}' \
#   "${GATEWAY_URL}/v1/sessions" | jq -r .id)
# curl -fsS \
#   -H "Authorization: Bearer ${APP_KEY}" \
#   -H "Content-Type: application/json" \
#   -d "{\"profile\":\"chat-fast\",\"session_id\":\"${SESSION_ID}\",\"input\":{\"instructions\":\"Remember this number: 42.\"}}" \
#   "${GATEWAY_URL}/v1/tasks?wait=60"
# curl -fsS -H "Authorization: Bearer ${APP_KEY}" "${GATEWAY_URL}/v1/sessions/${SESSION_ID}"
# curl -fsS -X DELETE -H "Authorization: Bearer ${APP_KEY}" "${GATEWAY_URL}/v1/sessions/${SESSION_ID}"

# --- Optional Admin Setup Reference (uses YOUR_ADMIN_TOKEN) ---
# ADMIN_TOKEN="${ADMIN_TOKEN:-YOUR_ADMIN_TOKEN}"
# ACCT_ID=$(curl -fsS -X POST "${GATEWAY_URL}/admin/v1/accounts" \
#   -H "Authorization: Bearer ${ADMIN_TOKEN}" -H "Content-Type: application/json" \
#   -d '{"name":"local-codex","engine":"codex","auth_method":"subscription"}' | jq -r .id)
# APP_ID=$(curl -fsS -X POST "${GATEWAY_URL}/admin/v1/applications" \
#   -H "Authorization: Bearer ${ADMIN_TOKEN}" -H "Content-Type: application/json" \
#   -d '{"name":"demo-app"}' | jq -r .id)
# curl -fsS -X PUT "${GATEWAY_URL}/admin/v1/applications/${APP_ID}/accounts" \
#   -H "Authorization: Bearer ${ADMIN_TOKEN}" -H "Content-Type: application/json" \
#   -d "[\"${ACCT_ID}\"]"
# curl -fsS -X POST "${GATEWAY_URL}/admin/v1/applications/${APP_ID}/keys" \
#   -H "Authorization: Bearer ${ADMIN_TOKEN}"
# curl -fsS -X POST "${GATEWAY_URL}/admin/v1/profiles" \
#   -H "Authorization: Bearer ${ADMIN_TOKEN}" -H "Content-Type: application/json" \
#   -d '{"name":"chat-fast","kind":"agent","capability":"chat","targets":[{"engine":"codex","model":"gpt-5.4"}]}'
