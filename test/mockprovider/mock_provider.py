"""Deterministic OpenAI-compatible mock provider for phase-0 gateway tests.

Standard library only. Run:  python3 -I shared/mock_provider.py --port 18080

The model name picks the behaviour, so a gateway can route to each one:
  mock-ok        normal answer; honours response_format json_schema with a fixed object
  mock-500       always HTTP 500
  mock-429       always HTTP 429 with Retry-After: 1
  mock-slow      waits 30 s before answering (timeouts, cancellation)
  mock-badjson   returns a 200 whose body is not JSON
  mock-flaky     fails with 500 on odd-numbered calls, succeeds on even ones
Streaming (stream: true) works for mock-ok and mock-slow.
/v1/embeddings returns a fixed 8-dimension vector per input.
GET /stats returns call counts per model, so tests can prove routing and fallback.
"""
import argparse
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODELS = ["mock-ok", "mock-500", "mock-429", "mock-slow", "mock-badjson", "mock-flaky", "mock-embed"]
CALLS: dict[str, int] = {}
LOCK = threading.Lock()
ANSWER = "The mock provider answered."


def count(model: str) -> int:
    with LOCK:
        CALLS[model] = CALLS.get(model, 0) + 1
        return CALLS[model]


def fixed_object(schema: dict) -> dict:
    """Build a value that satisfies simple JSON schemas (object/array/string/number/bool)."""
    kind = schema.get("type")
    if kind == "object":
        props = schema.get("properties", {})
        return {k: fixed_object(v) for k, v in props.items()}
    if kind == "array":
        return [fixed_object(schema.get("items", {"type": "string"}))]
    if kind in ("number", "integer"):
        return 42
    if kind == "boolean":
        return True
    return "mock"


def usage(prompt_tokens: int = 10, completion_tokens: int = 5) -> dict:
    return {"prompt_tokens": prompt_tokens, "completion_tokens": completion_tokens,
            "total_tokens": prompt_tokens + completion_tokens}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):  # keep test output quiet
        pass

    def send_json(self, status: int, body: dict, headers: dict | None = None) -> None:
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path.rstrip("/").endswith("/models"):
            self.send_json(200, {"object": "list", "data": [{"id": m, "object": "model", "owned_by": "mock"} for m in MODELS]})
        elif self.path == "/stats":
            with LOCK:
                self.send_json(200, dict(CALLS))
        elif self.path == "/health":
            self.send_json(200, {"ok": True})
        else:
            self.send_json(404, {"error": {"message": "not found"}})

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        try:
            req = json.loads(self.rfile.read(length) or b"{}")
        except json.JSONDecodeError:
            self.send_json(400, {"error": {"message": "invalid JSON body"}})
            return
        if self.path.rstrip("/").endswith("/embeddings"):
            self.embeddings(req)
        elif self.path.rstrip("/").endswith("/chat/completions"):
            self.chat(req)
        else:
            self.send_json(404, {"error": {"message": f"unsupported path {self.path}"}})

    def embeddings(self, req: dict) -> None:
        model = req.get("model", "mock-embed")
        count(model)
        inputs = req.get("input", [])
        inputs = [inputs] if isinstance(inputs, str) else inputs
        data = [{"object": "embedding", "index": i,
                 "embedding": [round(((len(t) + j) % 7) / 7, 4) for j in range(8)]} for i, t in enumerate(inputs)]
        self.send_json(200, {"object": "list", "data": data, "model": model, "usage": usage(len(inputs) * 4, 0)})

    def chat(self, req: dict) -> None:
        model = req.get("model", "mock-ok")
        n = count(model)
        if model == "mock-500" or (model == "mock-flaky" and n % 2 == 1):
            self.send_json(500, {"error": {"message": "mock provider failure", "type": "server_error"}})
            return
        if model == "mock-429":
            self.send_json(429, {"error": {"message": "mock rate limit", "type": "rate_limit"}}, {"Retry-After": "1"})
            return
        if model == "mock-badjson":
            raw = b"this is not json"
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
            return
        if model == "mock-slow":
            time.sleep(30)
        content = ANSWER
        fmt = req.get("response_format") or {}
        if fmt.get("type") == "json_schema":
            content = json.dumps(fixed_object(fmt.get("json_schema", {}).get("schema", {})))
        elif fmt.get("type") == "json_object":
            content = json.dumps({"answer": ANSWER})
        if req.get("stream"):
            self.stream(model, content)
            return
        self.send_json(200, {
            "id": f"chatcmpl-mock-{n}", "object": "chat.completion", "created": int(time.time()), "model": model,
            "choices": [{"index": 0, "message": {"role": "assistant", "content": content}, "finish_reason": "stop"}],
            "usage": usage(),
        })

    def stream(self, model: str, content: str) -> None:
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        words = content.split(" ")
        for i, w in enumerate(words):
            chunk = {"id": "chatcmpl-mock-stream", "object": "chat.completion.chunk", "model": model,
                     "choices": [{"index": 0, "delta": {"content": (w if i == 0 else " " + w)}, "finish_reason": None}]}
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
            self.wfile.flush()
            time.sleep(0.05)
        done = {"id": "chatcmpl-mock-stream", "object": "chat.completion.chunk", "model": model,
                "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}], "usage": usage()}
        self.wfile.write(f"data: {json.dumps(done)}\n\ndata: [DONE]\n\n".encode())
        self.wfile.flush()
        self.close_connection = True


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", default="0.0.0.0")
    parser.add_argument("--port", type=int, default=18080)
    args = parser.parse_args()
    server = ThreadingHTTPServer((args.host, args.port), Handler)
    print(f"mock provider listening on {args.host}:{args.port}", flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
