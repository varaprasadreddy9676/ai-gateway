#!/usr/bin/env python3
import json, os, pathlib, sys, time

name = pathlib.Path(sys.argv[0]).name
args = sys.argv[1:]
config = pathlib.Path(os.environ.get("CODEX_HOME", os.environ.get("CLAUDE_CONFIG_DIR", "/tmp/config")))
config.mkdir(parents=True, exist_ok=True)
cred = config / ("auth.json" if name == "codex" else ".credentials.json")

def logged_in():
    return cred.exists()

if name == "codex" and args[:2] == ["login", "--device-auth"]:
    print("https://auth.openai.com/codex/device", flush=True)
    print("Enter code: ABCD-EFGH", flush=True)
    action = sys.stdin.readline().strip()
    if action.startswith("approve"):
        cred.write_text(json.dumps({"fake": action}))
        print("diagnostic sk-abcdefghijklmnopqrstuvwxyz123456", file=sys.stderr, flush=True)
    elif action.startswith("SLEEP_"): time.sleep(int(action[6:]))
    sys.exit(0 if logged_in() else 1)
if name == "codex" and args[:2] == ["login", "status"]:
    print("Logged in using ChatGPT" if logged_in() else "Not logged in")
    sys.exit(0 if logged_in() else 1)
if name == "codex" and args[:2] == ["logout"]:
    cred.unlink(missing_ok=True); sys.exit(0)
if name == "claude" and args[:2] == ["auth", "login"]:
    print("Open https://claude.ai/oauth/authorize?code=true", flush=True)
    print("Paste code here:", flush=True)
    code = sys.stdin.readline().strip()
    if code and code != "invalid": cred.write_text(json.dumps({"fake": "claude", "code": code}))
    sys.exit(0 if logged_in() else 1)
if name == "claude" and args[:2] == ["auth", "status"]:
    expired = logged_in() and '"expired": true' in cred.read_text()
    print(json.dumps({"loggedIn": logged_in(), "loginExpiresAt": "2000-01-01T00:00:00Z" if expired else ("2099-01-01T00:00:00Z" if logged_in() else None), "authMethod": "claude.ai" if logged_in() else "none"}))
    sys.exit(0 if logged_in() else 1)
if name == "claude" and args[:2] == ["auth", "logout"]:
    cred.unlink(missing_ok=True); sys.exit(0)
print("unsupported fake CLI invocation", file=sys.stderr)
sys.exit(2)
