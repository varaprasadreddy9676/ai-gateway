#!/usr/bin/env node
/**
 * Argus json-cli backend bridge for ai-gateway.
 *
 * Argus calls this as:
 *   gateway-bridge.mjs <schemaPath> <cwd>
 * with the review prompt on stdin. The bridge exports the checkout to a gateway-readable
 * read-only workspace, submits an ai-gateway task, polls it, and prints the structured result.
 *
 * Readiness calls it with --version, which checks the gateway /readyz endpoint.
 */
import crypto from 'node:crypto'
import fs from 'node:fs/promises'
import path from 'node:path'

const VERSION = 'gateway-bridge/1'
const GATEWAY_URL = (process.env.GATEWAY_URL || 'http://127.0.0.1:8080').replace(/\/+$/, '')
const APP_KEY_FILE = process.env.GATEWAY_APP_KEY_FILE || '/run/ai-gateway/app-key'
const PROFILE = process.env.GATEWAY_PROFILE || 'argus-review'
const WORKSPACE_ROOT = process.env.GATEWAY_WORKSPACE_ROOT || '/var/lib/medics-mr-review/workspaces'
const DIRECT_WORKSPACE = /^(1|true|yes)$/i.test(process.env.GATEWAY_DIRECT_WORKSPACE || '')
const WAIT_MS = positiveInt(process.env.GATEWAY_WAIT_MS, 900_000)
const POLL_MS = positiveInt(process.env.GATEWAY_POLL_MS, 1_000)
const MAX_PROMPT_BYTES = 1_700_000

let taskId = ''
let exportDir = ''
let aborted = false
let cancelReason = ''

function positiveInt(raw, fallback) {
  const n = Number(raw)
  return Number.isFinite(n) && n > 0 ? n : fallback
}

function log(message) {
  process.stderr.write(`gateway-bridge: ${message}\n`)
}

async function appKey() {
  try {
    return (await fs.readFile(APP_KEY_FILE, 'utf8')).trim()
  } catch {
    throw new Error(`cannot read the gateway app key at ${APP_KEY_FILE}`)
  }
}

async function gateway(pathname, options = {}) {
  const res = await fetch(`${GATEWAY_URL}${pathname}`, options)
  const text = await res.text()
  let body
  try { body = text ? JSON.parse(text) : null } catch { body = null }
  if (!res.ok) {
    const detail = body?.error?.message || body?.message || text.slice(0, 300)
    throw new Error(`gateway ${res.status}: ${detail || 'request failed'}`)
  }
  return body
}

async function ready() {
  try {
    await gateway('/readyz')
    return true
  } catch (error) {
    log(error.message)
    return false
  }
}

async function readStdin() {
  const chunks = []
  for await (const chunk of process.stdin) chunks.push(chunk)
  return Buffer.concat(chunks).toString('utf8')
}

async function makeReadable(root) {
  const entries = await fs.readdir(root, { withFileTypes: true })
  for (const entry of entries) {
    const full = path.join(root, entry.name)
    if (entry.isSymbolicLink()) continue
    if (entry.isDirectory()) {
      await fs.chmod(full, 0o755)
      await makeReadable(full)
      continue
    }
    if (entry.isFile()) {
      const stat = await fs.stat(full)
      await fs.chmod(full, stat.mode & 0o111 ? 0o755 : 0o644)
    }
  }
}

async function exportWorkspace(cwd) {
  const stat = await fs.stat(cwd)
  if (!stat.isDirectory()) throw new Error(`workspace is not a directory: ${cwd}`)
  if (DIRECT_WORKSPACE) {
    const relative = path.relative(WORKSPACE_ROOT, cwd)
    if (!relative || relative.startsWith('..') || path.isAbsolute(relative)) {
      throw new Error('workspace is outside GATEWAY_WORKSPACE_ROOT')
    }
    log(`using workspace directly: ${cwd}`)
    return relative
  }
  await fs.mkdir(WORKSPACE_ROOT, { recursive: true })
  const dest = await fs.mkdtemp(path.join(WORKSPACE_ROOT, 'argus-'))
  exportDir = dest
  log(`exporting ${cwd} -> ${dest}`)
  await fs.cp(cwd, dest, { recursive: true, force: true, dereference: false })
  await fs.chmod(dest, 0o755)
  await makeReadable(dest)
  const relative = path.relative(WORKSPACE_ROOT, dest)
  if (!relative || relative.startsWith('..') || path.isAbsolute(relative)) {
    throw new Error('workspace export escaped GATEWAY_WORKSPACE_ROOT')
  }
  return relative
}

async function cancelTask(reason) {
  if (!taskId) return
  cancelReason = reason
  try {
    await gateway(`/v1/tasks/${encodeURIComponent(taskId)}`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${await appKey()}` },
    })
    log(`cancelled task ${taskId} (${reason})`)
  } catch (error) {
    log(`could not cancel task ${taskId}: ${error.message}`)
  }
}

async function main() {
  if (process.argv.includes('--version')) {
    if (!(await ready())) process.exit(1)
    process.stdout.write(`${VERSION}\n`)
    return
  }
  const [schemaPath, cwd] = process.argv.slice(2)
  if (!schemaPath || !cwd) throw new Error('usage: gateway-bridge.mjs <schemaPath> <cwd>')
  const key = await appKey()
  if (!(await ready())) throw new Error('gateway is not ready')
  const prompt = await readStdin()
  if (Buffer.byteLength(prompt) > MAX_PROMPT_BYTES) {
    throw new Error(`prompt is too large (${Buffer.byteLength(prompt)} bytes; limit ${MAX_PROMPT_BYTES})`)
  }
  let schema
  try {
    schema = JSON.parse(await fs.readFile(schemaPath, 'utf8'))
  } catch {
    throw new Error(`cannot read the output schema at ${schemaPath}`)
  }
  const relative = await exportWorkspace(cwd)
  // The agent sees the checkout at /workspace, not at Argus's host path.
  const instructions = prompt.split(cwd).join('/workspace')
  const idempotency = crypto.createHash('sha256').update(cwd).update('\0').update(prompt).digest('hex')
  const submitted = await gateway('/v1/tasks', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${key}`,
      'Content-Type': 'application/json',
      'Idempotency-Key': idempotency,
    },
    body: JSON.stringify({
      profile: PROFILE,
      input: { instructions, workspace: relative, workspace_write: false },
      output_schema: schema,
    }),
  })
  taskId = submitted?.id || submitted?.task?.id
  if (!taskId) throw new Error('gateway did not return a task id')
  log(`submitted task ${taskId}`)

  const deadline = Date.now() + WAIT_MS
  while (Date.now() < deadline) {
    if (aborted) {
      await cancelTask(cancelReason || 'signal')
      throw new Error(`cancelled (${cancelReason || 'signal'})`)
    }
    await new Promise((resolve) => setTimeout(resolve, POLL_MS))
    const task = await gateway(`/v1/tasks/${encodeURIComponent(taskId)}`, {
      headers: { Authorization: `Bearer ${key}` },
    })
    const status = task?.status
    if (status === 'succeeded') {
      const structured = task.result?.structured
      if (structured && typeof structured === 'object') {
        process.stdout.write(JSON.stringify(structured))
        return
      }
      if (typeof task.result?.text === 'string') {
        try {
          process.stdout.write(JSON.stringify(JSON.parse(task.result.text)))
          return
        } catch {
          throw new Error('gateway returned text that is not valid JSON')
        }
      }
      throw new Error('gateway returned no structured result')
    }
    if (status === 'failed' || status === 'timed_out' || status === 'cancelled' || status === 'canceled') {
      const message = task?.error?.message || task?.error?.type || status
      throw new Error(`gateway task ${status}: ${message}`)
    }
  }
  await cancelTask('bridge timeout')
  throw new Error(`gateway task did not finish within ${WAIT_MS}ms`)
}

function installSignals() {
  const onSignal = (signal) => {
    if (aborted) process.exit(130)
    aborted = true
    cancelReason = signal
    log(`received ${signal}; cancelling`)
    setTimeout(() => process.exit(130), 5000).unref()
  }
  process.on('SIGTERM', () => onSignal('SIGTERM'))
  process.on('SIGINT', () => onSignal('SIGINT'))
}

installSignals()
try {
  await main()
} catch (error) {
  log(error instanceof Error ? error.message : String(error))
  process.exitCode = 1
} finally {
  if (exportDir) {
    try { await fs.rm(exportDir, { recursive: true, force: true }) } catch (error) { log(`cleanup failed: ${error.message}`) }
  }
}
