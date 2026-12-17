#!/usr/bin/env python3
"""Deterministic stand-in for codex, claude and agy command line tools."""
import json
import os
import sys
import time

name=os.path.basename(sys.argv[0])
args=sys.argv[1:]
prompt=" ".join(args)
if name in ("codex", "custom") and not (name == "custom" and "--interactive" in args):
    try: prompt += " " + sys.stdin.read()
    except Exception: pass
if name == "custom" and "--interactive" in args:
    first = sys.stdin.readline().strip()
    print(json.dumps({"question": "Need input", "seen": first}), flush=True)
    answer = sys.stdin.readline().strip()
    print(json.dumps({"text": "INTERACTIVE ANSWER: " + answer}), flush=True)
    sys.exit(0)
if "CHECK_KEY" in prompt:
    prompt += " KEY_ENV=" + os.environ.get("OPENAI_API_KEY", os.environ.get("ANTHROPIC_API_KEY", "<missing>"))
if "READ_FILE" in prompt:
    requested = prompt.split("READ_FILE", 1)[1].strip().split()[0]
    try:
        with open(os.path.join("/workspace", requested), encoding="utf-8") as input_file:
            prompt += " FILE_CONTENT=" + input_file.read()
    except (OSError, IndexError):
        prompt += " FILE_CONTENT=<unreadable>"
if "MOUNT_PROBE" in prompt:
    parts = prompt.split("MOUNT_PROBE", 1)[1].split()
    alias, rel = parts[0], parts[1]
    try:
        with open(os.path.join("/mounts", alias, rel), encoding="utf-8") as mounted:
            prompt += " MOUNT_CONTENT=" + mounted.read()
    except OSError as exc:
        prompt += f" MOUNT_CONTENT=err:{exc.errno}"
    try:
        with open(os.path.join("/mounts", alias, ".gw-probe"), "w", encoding="utf-8") as probe:
            probe.write("x")
        prompt += " MOUNT_WRITE=ok"
    except OSError as exc:
        prompt += f" MOUNT_WRITE=err:{exc.errno}"
    try:
        prompt += " MOUNT_LIST=" + ",".join(sorted(os.listdir("/mounts")))
    except OSError:
        prompt += " MOUNT_LIST=<none>"
if "MARKER_PROBE" in prompt:
    # Reports what an earlier execution left behind, then leaves its own marks. Used to prove that a
    # warm container never carries state from one task to the next.
    seen = []
    for label, p in (("tmp", "/tmp/.gw-marker"), ("out", "/out/.gw-marker"), ("workspace", "/workspace/.gw-marker")):
        seen.append(label + ":" + ("1" if os.path.exists(p) else "0"))
    seen.append("env:" + ("1" if os.environ.get("GW_MARKER_ENV") else "0"))
    seen.append("key:" + os.environ.get("OPENAI_API_KEY", os.environ.get("ANTHROPIC_API_KEY", "none")))
    seen.append("procs:" + str(len([d for d in os.listdir("/proc") if d.isdigit()])))
    prompt += " MARKER_BEFORE=" + ",".join(seen)
    for p in ("/tmp/.gw-marker", "/out/.gw-marker"):
        try:
            open(p, "w").write("x")
        except OSError:
            pass
if "ANALYZE" in prompt:
    # Stands in for an analysis program: exact decimal arithmetic over a read-only CSV mount, outputs and
    # the script written under /out so the reproducibility manifest can record them.
    import csv, json
    from decimal import Decimal
    parts = prompt.split("ANALYZE", 1)[1].split()
    alias, rel = parts[0], parts[1]
    with open(os.path.join("/mounts", alias, rel), encoding="utf-8", newline="") as src:
        rows = list(csv.DictReader(src))
    total = sum((Decimal(r["amount"]) for r in rows), Decimal("0"))
    seen, exceptions = set(), []
    for r in rows:
        if Decimal(r["amount"]) < 0 or r["id"] in seen:
            exceptions.append(r)
        seen.add(r["id"])
    os.makedirs("/out", exist_ok=True)
    with open("/out/analysis.py", "w", encoding="utf-8") as script:
        script.write("# reconcile v1: sum amounts exactly (Decimal), list negative or duplicate ids\n")
    with open("/out/totals.json", "w", encoding="utf-8") as out:
        out.write(json.dumps({"rows": len(rows), "total": str(total)}, sort_keys=True))
    with open("/out/exceptions.csv", "w", encoding="utf-8", newline="") as out:
        w = csv.writer(out, lineterminator="\n")
        w.writerow(["id", "amount"])
        for e in exceptions:
            w.writerow([e["id"], e["amount"]])
    prompt += " ANALYZED_TOTAL=" + str(total) + " EXCEPTIONS=" + str(len(exceptions))
if "HOG_MEMORY" in prompt:
    hog = []
    while True:
        hog.append(b"x" * (32 << 20))
if "FILL_OUT" in prompt:
    os.makedirs("/out", exist_ok=True)
    for i in range(5):
        with open("/out/f%d.bin" % i, "wb") as out:
            out.write(b"x" * 1024)
if "WRITE_WORKSPACE" in prompt:
    try:
        with open("/workspace/.gw-write-probe", "w", encoding="utf-8") as probe:
            probe.write("x")
        prompt += " WORKSPACE_WRITE=ok"
    except OSError as exc:
        prompt += f" WORKSPACE_WRITE=err:{exc.errno}"
if "FAIL_AUTH" in prompt and os.environ.get("FAKECLI_AUTH_FAILURE", "1") != "0":
    print("authentication expired", file=sys.stderr); sys.exit(42)
if "FAIL_RATE" in prompt and os.environ.get("FAKECLI_AUTH_FAILURE", "1") != "0":
    print("429 Too Many Requests", file=sys.stderr); sys.exit(1)
if "LOSE_SESSION" in prompt and ("--resume" in args or "resume" in args):
    print("session not found", file=sys.stderr); sys.exit(1)
if "FAIL_MODEL" in prompt:
    print("the model is not supported for this account", file=sys.stderr); sys.exit(1)
if "SLEEP_" in prompt:
    try: time.sleep(int(prompt.split("SLEEP_",1)[1].split()[0]))
    except Exception: time.sleep(600)
answer="FAKE ANSWER: "+prompt[-4000:]
if "WRITE_OUT" in prompt:
    os.makedirs("/out", exist_ok=True)
    with open("/out/generated.txt", "w", encoding="utf-8") as artifact:
        artifact.write("fake artifact")
schema_path = None
for flag in ("--output-schema", "--json-schema"):
    if flag in args and args.index(flag) + 1 < len(args):
        schema_path = args[args.index(flag) + 1]

def value_for_schema(schema):
    if not isinstance(schema, dict):
        return answer
    if "enum" in schema and schema["enum"]:
        return schema["enum"][0]
    kind = schema.get("type")
    if kind == "object":
        return {key: value_for_schema(value) for key, value in schema.get("properties", {}).items()}
    if kind == "array":
        return [value_for_schema(schema.get("items", {}))]
    if kind == "integer":
        return 1
    if kind == "number":
        return 1.0
    if kind == "boolean":
        return True
    if kind == "null":
        return None
    if kind == "string" or kind is None:
        return answer
    return answer

structured = {"answer": answer}
if schema_path:
    try:
        with open(schema_path, encoding="utf-8") as schema_file:
            structured = value_for_schema(json.load(schema_file))
    except (OSError, ValueError):
        pass
if "BAD_SCHEMA" in prompt:
    structured = {"unexpected": "malformed"}
if name == "codex":
    if schema_path:
        answer = json.dumps(structured)
    print(json.dumps({"type":"thread.started","thread_id":"fake-thread"}))
    if "TOOL_EVENT" in prompt:
        print(json.dumps({"type":"item.started","item":{"id":"cmd-1","type":"command_execution","command":"echo tool"}}))
        print(json.dumps({"type":"item.completed","item":{"id":"cmd-1","type":"command_execution","command":"echo tool","aggregated_output":"tool-output","exit_code":0}}))
        print(json.dumps({"type":"item.completed","item":{"id":"reason-1","type":"reasoning","text":"tool reasoning"}}))
    print(json.dumps({"type":"item.completed","item":{"type":"agent_message","text":answer}}))
    print(json.dumps({"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}))
elif name == "custom":
    session = "custom-session"
    if "--resume" in args and args.index("--resume") + 1 < len(args):
        session = args[args.index("--resume") + 1]
    if "READ_INPUT" in prompt:
        try:
            with open("/workspace/notes.txt", encoding="utf-8") as input_file:
                prompt += " FILE_CONTENT=" + input_file.read()
        except OSError:
            prompt += " FILE_CONTENT=<unreadable>"
    text = "CUSTOM ANSWER: " + prompt.replace("--json", "").strip()
    if "--json" in args:
        print(json.dumps({"result": {"text": text, "session_id": session}, "usage": {"input_tokens": 4, "output_tokens": 5}}))
    else:
        print(text)
elif name == "claude":
    print(json.dumps({"type":"system","subtype":"init","session_id":"fake-session"}))
    if "TOOL_EVENT" in prompt:
        print(json.dumps({"type":"assistant","message":{"content":[{"type":"thinking","thinking":"tool reasoning"},{"type":"tool_use","id":"tool-1","name":"Read","input":{"file_path":"notes.txt"}},{"type":"text","text":"using a tool"}]}}))
        print(json.dumps({"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tool-1","content":"tool-output"}]}}))
    print(json.dumps({"type":"assistant","message":{"content":[{"type":"text","text":answer}]}}))
    print(json.dumps({"type":"result","result":answer,"structured_output":structured,"usage":{"input_tokens":1,"output_tokens":2}}))
else:
    print(json.dumps({"type":"result","result":answer,"structured_output":structured,"usage":{"input_tokens":1,"output_tokens":2}}))
