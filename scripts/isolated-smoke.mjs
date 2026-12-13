import fs from "node:fs/promises";
import { randomBytes } from "node:crypto";
import assert from "node:assert/strict";
const env = process.env;
for (const name of [
  "GATEWAY_APP_KEY_FILE",
  "GATEWAY_URL",
  "GATEWAY_PROFILE",
  "GATEWAY_WORKSPACE_ROOT",
]) {
  if (!env[name]) throw Error("Missing " + name);
}
const key = (await fs.readFile(env.GATEWAY_APP_KEY_FILE, "utf8")).trim();
const dir = await fs.mkdtemp(env.GATEWAY_WORKSPACE_ROOT + "/probe-");
const nonce = randomBytes(16).toString("hex"),
  revision = randomBytes(20).toString("hex");
async function api(path, body) {
  const res = await fetch(new URL("/v1/tasks" + path, env.GATEWAY_URL), {
    method: body ? "POST" : "GET",
    headers: {
      Authorization: "Bearer " + key,
      "Content-Type": "application/json",
    },
    body: body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(10000),
  });
  if (!res.ok) throw Error("gateway HTTP " + res.status);
  return res.json();
}
let pending;
try {
  await fs.chmod(dir, 0o755);
  await fs.mkdir(dir + "/.git");
  await fs.mkdir(dir + "/.codex");
  await fs.writeFile(dir + "/.git/HEAD", revision + "\n");
  await fs.writeFile(
    dir + "/.codex/config.toml",
    'model = "invalid-project-model"\n',
  );
  await fs.writeFile(dir + "/check.txt", nonce);
  let task = await api("", {
    profile: env.GATEWAY_PROFILE,
    input: {
      instructions:
        "Read check.txt from /source via cat. Return its exact contents in nonce. Do not change files.",
      workspace: dir.split("/").pop(),
      workspace_mode: "isolated_readonly",
      source_revision: revision,
    },
    output_schema: {
      type: "object",
      properties: { nonce: { type: "string" } },
      additionalProperties: false,
      required: ["nonce"],
    },
  });
  pending = task.id;
  console.log(task.id);
  for (let i = 0; i < 120; i++) {
    await new Promise((r) => setTimeout(r, 2000));
    task = await api("/" + task.id);
    if (["failed", "succeeded", "cancelled", "timed_out"].includes(task.status))
      break;
  }
  if (task.status !== "succeeded")
    throw Error("Probe " + task.status + " " + (task.error?.code ?? ""));
  pending = undefined;
  assert.ok(task.result?.structured?.nonce === nonce);
  assert.ok((await fs.readFile(dir + "/check.txt", "utf8")) === nonce);
  console.log("PASS isolated read");
} finally {
  if (pending)
    await fetch(new URL("/v1/tasks/" + pending, env.GATEWAY_URL), {
      method: "DELETE",
      headers: { Authorization: "Bearer " + key },
      signal: AbortSignal.timeout(5000),
    }).catch(() => {});
  await fs.rm(dir, { recursive: true, force: true });
}
