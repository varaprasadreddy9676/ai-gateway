"""Tasks API example using Python standard library (/v1/tasks*)."""

import json
import os
import time
import urllib.error
import urllib.request
import uuid

GATEWAY_URL = os.getenv("GATEWAY_URL", "YOUR_GATEWAY_URL").rstrip("/")
APP_KEY = os.getenv("APP_KEY", "YOUR_APP_KEY")


class GatewayError(RuntimeError):
    def __init__(self, status: int, body: dict) -> None:
        self.status = status
        self.body = body
        err = body.get("error", {})
        super().__init__(
            f"HTTP {status} [{err.get('type', 'unknown')}]: {err.get('message', '')} "
            f"(request_id={err.get('request_id', '')})"
        )


def request_json(method: str, path: str, payload: dict | None = None, headers: dict | None = None) -> tuple[int, dict]:
    req_headers = {
        "Authorization": f"Bearer {APP_KEY}",
        "Accept": "application/json",
    }
    data = None
    if payload is not None:
        req_headers["Content-Type"] = "application/json"
        data = json.dumps(payload).encode("utf-8")
    if headers:
        req_headers.update(headers)

    req = urllib.request.Request(f"{GATEWAY_URL}{path}", data=data, headers=req_headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=130) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            body = json.loads(raw)
        except json.JSONDecodeError:
            body = {"error": {"type": "http_error", "message": raw, "request_id": "", "details": None}}
        raise GatewayError(exc.code, body) from exc


def stream_task_events(task_id: str) -> None:
    """Read SSE events from /v1/tasks/{id}/events until a terminal event arrives."""
    req = urllib.request.Request(
        f"{GATEWAY_URL}/v1/tasks/{task_id}/events",
        headers={"Authorization": f"Bearer {APP_KEY}", "Accept": "text/event-stream"},
        method="GET",
    )
    event_type = None
    with urllib.request.urlopen(req, timeout=130) as resp:
        for raw_line in resp:
            line = raw_line.decode("utf-8").rstrip("\r\n")
            if line.startswith("event: "):
                event_type = line[len("event: "):]
            elif line.startswith("data: "):
                data = line[len("data: "):]
                print(f"SSE [{event_type}]: {data}")
                if event_type in {"result", "failed", "timed_out", "cancelled"}:
                    break


def main() -> None:
    # 1. Long-polled task with inline files, output_schema, and Idempotency-Key
    status, sync_task = request_json(
        "POST",
        "/v1/tasks?wait=60",
        payload={
            "profile": "chat-fast",
            "input": {
                "instructions": "Extract the title and word count of doc.txt as JSON.",
                "files": [{"name": "doc.txt", "text": "Gateway Docs\nFast and reliable routing."}],
            },
            "output_schema": {
                "type": "object",
                "properties": {
                    "title": {"type": "string"},
                    "words": {"type": "integer"},
                },
                "required": ["title", "words"],
                "additionalProperties": False,
            },
        },
        headers={"Idempotency-Key": str(uuid.uuid4())},
    )
    print(f"Sync task HTTP {status}:", json.dumps(sync_task, indent=2))

    # 2. Asynchronous task -> stream SSE events -> poll final state
    status, async_task = request_json(
        "POST",
        "/v1/tasks",
        payload={
            "profile": "code-review",
            "input": {"instructions": "Suggest one improvement for README clarity."},
        },
    )
    task_id = async_task["id"]
    print(f"Queued task {task_id} (HTTP {status})")

    stream_task_events(task_id)

    _, final_task = request_json("GET", f"/v1/tasks/{task_id}")
    print("Final task:", json.dumps(final_task, indent=2))

    # 3. Example cancellation (only succeeds while queued or running)
    if final_task["status"] in {"queued", "running"}:
        time.sleep(0.2)
        _, cancelled = request_json("DELETE", f"/v1/tasks/{task_id}")
        print("Cancelled:", cancelled["status"])


if __name__ == "__main__":
    main()
