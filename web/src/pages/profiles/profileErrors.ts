import { ApiError } from '../../api'

export interface ParsedProfileApiErrors {
  formError?: string
  nameError?: string
  timeoutError?: string
  defaultsError?: string
  capabilityError?: string
  sandboxError?: string
  allowedToolsError?: string
  policyError?: string
  targetErrors: Record<number, string>
}

function assignByPath(
  path: string,
  msg: string,
  out: ParsedProfileApiErrors,
): boolean {
  const targetMatch = path.match(/targets(?:\[(\d+)\]|\.(\d+))/i)
  if (targetMatch) {
    const idx = Number(targetMatch[1] ?? targetMatch[2])
    if (Number.isInteger(idx) && idx >= 0) {
      out.targetErrors[idx] = out.targetErrors[idx]
        ? `${out.targetErrors[idx]}; ${msg}`
        : msg
      return true
    }
  }
  if (/^name$/i.test(path)) {
    out.nameError = msg
    return true
  }
  if (/^timeout_s$/i.test(path) || /^timeout$/i.test(path)) {
    out.timeoutError = msg
    return true
  }
  if (/^defaults$/i.test(path)) {
    out.defaultsError = msg
    return true
  }
  if (/^capability$/i.test(path)) {
    out.capabilityError = msg
    return true
  }
  if (/^(?:policy\.)?sandbox$/i.test(path)) {
    out.sandboxError = msg
    return true
  }
  if (/^(?:policy\.)?allowed_tools$/i.test(path)) {
    out.allowedToolsError = msg
    return true
  }
  if (/^policy$/i.test(path)) {
    out.policyError = msg
    return true
  }
  return false
}

export function parseProfileApiError(error: unknown): ParsedProfileApiErrors {
  const out: ParsedProfileApiErrors = { targetErrors: {} }
  if (!error) return out

  const message = error instanceof Error ? error.message : String(error)
  const details = error instanceof ApiError ? error.details : undefined

  let matchedAny = false

  if (details && typeof details === 'object') {
    if (Array.isArray(details)) {
      for (const item of details) {
        if (item && typeof item === 'object') {
          const rec = item as Record<string, unknown>
          const path = String(rec.field ?? rec.path ?? rec.loc ?? '')
          const msg = String(rec.message ?? rec.msg ?? rec.error ?? '')
          if (path && msg && assignByPath(path, msg, out)) {
            matchedAny = true
          }
        }
      }
    } else {
      for (const [key, val] of Object.entries(details as Record<string, unknown>)) {
        if (typeof val === 'string' && assignByPath(key, val, out)) {
          matchedAny = true
        } else if (Array.isArray(val)) {
          const joined = val.filter((v) => typeof v === 'string').join(', ')
          if (joined && assignByPath(key, joined, out)) matchedAny = true
        }
      }
    }
  }

  // Fallback: inspect message for targets[i] or target N references
  if (!matchedAny && message) {
    const idxMatch =
      message.match(/targets\[(\d+)\]/i) ?? message.match(/\btarget\s+(\d+)\b/i)
    if (idxMatch) {
      const rawNum = Number(idxMatch[1])
      // "targets[0]" is 0-indexed, whereas "target 1" is typically 1-indexed
      const idx = message.toLowerCase().includes('targets[') ? rawNum : Math.max(0, rawNum - 1)
      if (Number.isInteger(idx)) {
        out.targetErrors[idx] = message
        matchedAny = true
      }
    } else if (/\bsandbox\b/i.test(message)) {
      out.sandboxError = message
      matchedAny = true
    } else if (/\ballowed_tools\b/i.test(message)) {
      out.allowedToolsError = message
      matchedAny = true
    }
  }

  if (!matchedAny || message) {
    out.formError = message
  }

  return out
}
