import type { AgentPolicy } from '../../api'

export const SANDBOX_VALUES = [
  '',
  'read-only',
  'workspace-write',
  'danger-full-access',
] as const

export type SandboxValue = (typeof SANDBOX_VALUES)[number]

export const SANDBOX_OPTIONS: { value: string; label: string }[] = [
  { value: '__default__', label: 'Default' },
  { value: 'read-only', label: 'read-only' },
  { value: 'workspace-write', label: 'workspace-write' },
  { value: 'danger-full-access', label: 'danger-full-access' },
]

export function normalizeSandboxValue(raw?: string): SandboxValue {
  if (raw === 'read-only' || raw === 'workspace-write' || raw === 'danger-full-access') {
    return raw
  }
  return ''
}

export type ParsedToolsResult =
  | { valid: true; tools: string[] }
  | { valid: false; error: string }

export function parseAllowedToolsInput(raw: string): ParsedToolsResult {
  if (raw.trim() === '') {
    return { valid: true, tools: [] }
  }
  const parts = raw.split(',').map((part) => part.trim())
  const seen = new Set<string>()
  const tools: string[] = []
  for (const part of parts) {
    if (part.length === 0 || part.length > 64) {
      return {
        valid: false,
        error: 'Each tool name must be 1–64 characters.',
      }
    }
    if (seen.has(part)) {
      return {
        valid: false,
        error: `Duplicate tool "${part}".`,
      }
    }
    seen.add(part)
    tools.push(part)
  }
  if (tools.length > 32) {
    return {
      valid: false,
      error: 'At most 32 tools may be allowed.',
    }
  }
  return { valid: true, tools }
}

export function formatPolicySummary(policy?: AgentPolicy | null): string | null {
  if (!policy) return null
  const sandbox = policy.sandbox?.trim() ?? ''
  const tools = Array.isArray(policy.allowed_tools)
    ? policy.allowed_tools.map((t) => t.trim()).filter(Boolean)
    : []
  const parts: string[] = []
  if (sandbox) parts.push(sandbox)
  if (tools.length > 0) parts.push(tools.join(', '))
  return parts.length > 0 ? parts.join(' · ') : null
}
