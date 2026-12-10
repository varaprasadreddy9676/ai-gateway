export type EngineMeta = {
  id: string
  label: string
  shortName: string
  color: string
  bg: string
}

const ENGINES: Record<string, EngineMeta> = {
  codex: {
    id: 'codex',
    label: 'Codex',
    shortName: 'CX',
    color: '#10b981',
    bg: 'rgba(16, 185, 129, 0.14)',
  },
  claude_code: {
    id: 'claude_code',
    label: 'Claude Code',
    shortName: 'CC',
    color: '#f97316',
    bg: 'rgba(249, 115, 22, 0.14)',
  },
  agy: {
    id: 'agy',
    label: 'Antigravity',
    shortName: 'AG',
    color: '#818cf8',
    bg: 'rgba(99, 102, 241, 0.16)',
  },
  openai: {
    id: 'openai',
    label: 'OpenAI',
    shortName: 'OA',
    color: '#14b8a6',
    bg: 'rgba(20, 184, 166, 0.14)',
  },
  anthropic: {
    id: 'anthropic',
    label: 'Anthropic',
    shortName: 'AN',
    color: '#f59e0b',
    bg: 'rgba(245, 158, 11, 0.14)',
  },
  gemini: {
    id: 'gemini',
    label: 'Gemini',
    shortName: 'GM',
    color: '#60a5fa',
    bg: 'rgba(59, 130, 246, 0.15)',
  },
  ollama: {
    id: 'ollama',
    label: 'Ollama',
    shortName: 'OL',
    color: '#c084fc',
    bg: 'rgba(168, 85, 247, 0.14)',
  },
  openai_compatible: {
    id: 'openai_compatible',
    label: 'OpenAI-compatible',
    shortName: 'OC',
    color: '#94a3b8',
    bg: 'rgba(148, 163, 184, 0.14)',
  },
}

export function getEngineMeta(engine?: string | null): EngineMeta {
  const key = (engine || '').toLowerCase().trim()
  if (key && ENGINES[key]) return ENGINES[key]
  const clean = engine?.trim() || 'Unknown'
  const short = clean.slice(0, 2).toUpperCase() || '??'
  return {
    id: key || 'unknown',
    label: clean,
    shortName: short,
    color: '#94a3b8',
    bg: 'rgba(148, 163, 184, 0.14)',
  }
}

export function engineLabel(engine?: string | null): string {
  return getEngineMeta(engine).label
}

/**
 * Extract a clean `vX.Y(.Z)` version string from raw CLI output that may
 * include leading warning lines (e.g. "WARNING: proc...\ncodex-cli 0.175.0").
 */
export function formatEngineVersion(raw?: string | null): string | null {
  if (!raw) return null
  const lines = raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
  if (lines.length === 0) return null
  const lastLine = lines[lines.length - 1]
  const match = lastLine.match(/\d+\.\d+(?:\.\d+)?/)
  return match ? `v${match[0]}` : null
}

export type HealthTone = 'success' | 'danger' | 'warn' | 'neutral'

export type HealthInfo = {
  key: string
  label: string
  tone: HealthTone
}

export function healthLabel(status?: string | null, enabled = true): HealthInfo {
  if (!enabled) return { key: 'disabled', label: 'Disabled', tone: 'neutral' }
  const raw = (status || 'unknown').toLowerCase().trim().replaceAll(' ', '_')

  if (['up', 'healthy', 'connected', 'ok', 'online'].includes(raw)) {
    return { key: 'connected', label: 'Connected', tone: 'success' }
  }
  if (['down', 'offline', 'error', 'unreachable'].includes(raw)) {
    return { key: 'down', label: 'Down', tone: 'danger' }
  }
  if (raw === 'expired') {
    return { key: 'expired', label: 'Sign-in expired', tone: 'warn' }
  }
  if (['auth_required', 'authentication_required', 'unauthorized'].includes(raw)) {
    return { key: 'authentication_required', label: 'Sign-in required', tone: 'warn' }
  }
  if (raw === 'rate_limited') {
    return { key: 'rate_limited', label: 'Rate-limited', tone: 'warn' }
  }
  if (['cooldown', 'cooling_down'].includes(raw)) {
    return { key: 'cooling_down', label: 'Cooling down', tone: 'warn' }
  }
  if (raw === 'disabled') {
    return { key: 'disabled', label: 'Disabled', tone: 'neutral' }
  }
  if (raw === 'unknown' || !raw) {
    return { key: 'unknown', label: 'Not checked', tone: 'neutral' }
  }

  return {
    key: raw,
    label: raw.replaceAll('_', ' ').replace(/\b\w/g, (c) => c.toUpperCase()),
    tone: 'neutral',
  }
}
