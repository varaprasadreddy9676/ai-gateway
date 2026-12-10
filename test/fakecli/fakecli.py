#!/usr/bin/env python3
"""Deterministic stand-in for codex, claude and agy command line tools."""
import json, os, sys, time

name=os.path.basename(sys.argv[0])
args=sys.argv[1:]
prompt=" ".join(args)
if name == "codex":
    try: prompt += " " + sys.stdin.read()
    except Exception: pass
if "FAIL_AUTH" in prompt:
    print("authentication expired", file=sys.stderr); sys.exit(42)
if "SLEEP_" in prompt:
    try: time.sleep(int(prompt.split("SLEEP_",1)[1].split()[0]))
    except Exception: time.sleep(600)
answer="FAKE ANSWER: "+prompt[-4000:]
if name == "codex":
    print(json.dumps({"type":"thread.started","thread_id":"fake-thread"}))
    print(json.dumps({"type":"item.completed","item":{"type":"agent_message","text":answer}}))
    print(json.dumps({"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}))
elif name == "claude":
    print(json.dumps({"type":"system","subtype":"init","session_id":"fake-session"}))
    print(json.dumps({"type":"assistant","message":{"content":[{"type":"text","text":answer}]}}))
    print(json.dumps({"type":"result","result":answer,"structured_output":{"answer":answer},"usage":{"input_tokens":1,"output_tokens":2}}))
else:
    print(json.dumps({"type":"result","result":answer,"structured_output":{"answer":answer},"usage":{"input_tokens":1,"output_tokens":2}}))
