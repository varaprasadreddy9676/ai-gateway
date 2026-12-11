import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { createApi, type EngineDescriptor } from '../api'
import { useAuth } from '../app/AuthContext'
import { getAdminToken } from './auth'

export type EngineMeta = {
  id: string
  label: string
  shortName: string
  color: string
  bg: string
}

export const FALLBACK_ENGINES: EngineDescriptor[] = [
  {
    name: 'codex',
    kind: 'agent',
    display_name: 'Codex',
    description: 'OpenAI Codex CLI',
    capabilities: ['tasks', 'sessions', 'subscription', 'api_key'],
  },
  {
    name: 'claude_code',
    kind: 'agent',
    display_name: 'Claude Code',
    description: 'Anthropic Claude Code CLI',
    capabilities: ['tasks', 'sessions', 'subscription', 'api_key'],
  },
  {
    name: 'agy',
    kind: 'agent',
    display_name: 'Antigravity',
    description: 'Google Antigravity CLI',
    capabilities: ['tasks', 'sessions', 'subscription'],
  },
  {
    name: 'custom',
    kind: 'agent',
    display_name: 'Custom CLI',
    description: 'Operator-supplied CLI agent',
    capabilities: ['tasks', 'sessions', 'resume', 'api_key'],
  },
  {
    name: 'openai',
    kind: 'model',
    display_name: 'OpenAI',
    description: 'OpenAI models through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
  {
    name: 'anthropic',
    kind: 'model',
    display_name: 'Anthropic',
    description: 'Anthropic models through Bifrost',
    capabilities: ['chat'],
  },
  {
    name: 'gemini',
    kind: 'model',
    display_name: 'Google Gemini',
    description: 'Gemini models through Bifrost',
    capabilities: ['chat'],
  },
  {
    name: 'ollama',
    kind: 'model',
    display_name: 'Ollama',
    description: 'Local Ollama endpoint through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
  {
    name: 'openai_compatible',
    kind: 'model',
    display_name: 'OpenAI-compatible',
    description: 'Any OpenAI-compatible endpoint through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
]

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
  custom: {
    id: 'custom',
    label: 'Custom CLI',
    shortName: 'CU',
    color: '#64748b',
    bg: 'rgba(100, 116, 139, 0.14)',
  },
}

export function getEngineMeta(
  engine?: string | null,
  registry?: EngineDescriptor[],
): EngineMeta {
  const key = (engine || '').toLowerCase().trim()
  const registered = registry?.find((d) => d.name.toLowerCase() === key)
  if (key && ENGINES[key]) {
    return registered?.display_name
      ? { ...ENGINES[key], label: registered.display_name }
      : ENGINES[key]
  }
  const clean = registered?.display_name || engine?.trim() || 'Unknown'
  const short = clean.slice(0, 2).toUpperCase() || '??'
  return {
    id: key || 'unknown',
    label: clean,
    shortName: short,
    color: '#94a3b8',
    bg: 'rgba(148, 163, 184, 0.14)',
  }
}

export function engineLabel(
  engine?: string | null,
  registry?: EngineDescriptor[],
): string {
  return getEngineMeta(engine, registry).label
}

export function useEngineRegistry() {
  const { identity } = useAuth()
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const query = useQuery({
    queryKey: ['engines'],
    queryFn: ({ signal }) => api.engines(signal),
    enabled: Boolean(token) || Boolean(identity),
    staleTime: 5 * 60_000,
    retry: false,
  })
  const engines = useMemo(() => {
    const list = query.data?.engines
    return Array.isArray(list) && list.length > 0 ? list : FALLBACK_ENGINES
  }, [query.data])

  return {
    ...query,
    engines,
  }
}

/**
 * Starter template and field reference for custom CLI accounts (`engine: "custom"`).
 */
export const CUSTOM_ENGINE_DOC_URL =
  'https://github.com/varaprasadreddy9676/ai-gateway/blob/main/docs/CUSTOM-ENGINES.md'

export const CUSTOM_ENGINE_FIELDS_HINT =
  'Fields: command, input, output, text_path, delta_path, session_id_path, resume_command, env, api_key_env, network, state_paths, interactive, events, login_command, logout_command, health_command, version_command, version_regex.'

export function customEngineTemplate(
  authMethod: 'none' | 'api_key' | 'subscription' | string = 'api_key',
): string {
  const base: Record<string, unknown> = {
    command: ['my-agent', 'run', '--json'],
    input: 'stdin',
    output: 'json',
    text_path: 'result.text',
    session_id_path: 'result.session_id',
    resume_command: ['my-agent', 'run', '--json', '--resume', '{session_id}'],
    env: { MY_AGENT_HOME: '{state}' },
    network: authMethod === 'api_key' || authMethod === 'subscription' ? 'agent' : 'none',
    state_paths: ['.config/my-agent/auth.json'],
    interactive: false,
  }
  if (authMethod === 'api_key') {
    base.api_key_env = 'MY_AGENT_API_KEY'
  }
  if (authMethod === 'subscription') {
    base.login_command = ['my-agent', 'login', '--state', '{state}']
    base.logout_command = ['my-agent', 'logout']
    base.health_command = ['my-agent', 'status']
  }
  return JSON.stringify(base, null, 2)
}

const MODEL_ENGINE_NAMES = new Set([
  'openai',
  'anthropic',
  'gemini',
  'ollama',
  'openai_compatible',
])

export function isModelEngine(engine: string, descriptors?: EngineDescriptor[]): boolean {
  const match = descriptors?.find((item) => item.name === engine)
  if (match) return match.kind === 'model'
  return MODEL_ENGINE_NAMES.has(engine)
}

/**
 * Environment variable receiving the decrypted API key for CLI `api_key` accounts.
 */
export function cliApiKeyEnvHint(engine: string, config?: Record<string, unknown>): string | null {
  const override = typeof config?.api_key_env === 'string' ? config.api_key_env.trim() : ''
  if (override) return override
  switch (engine) {
    case 'codex':
      return 'OPENAI_API_KEY'
    case 'claude_code':
      return 'ANTHROPIC_API_KEY'
    case 'agy':
      return 'GEMINI_API_KEY'
    default:
      return null
  }
}

export function parseExtraHeadersJson(raw: string): Record<string, string> | undefined {
  const trimmed = raw.trim()
  if (!trimmed) return undefined
  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch (err) {
    throw new Error(
      `Extra headers must be valid JSON: ${err instanceof Error ? err.message : String(err)}`,
    )
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('Extra headers must be a JSON object mapping header names to string values.')
  }
  const out: Record<string, string> = {}
  for (const [key, val] of Object.entries(parsed)) {
    if (typeof val !== 'string') {
      throw new Error(`Header "${key}" value must be a string.`)
    }
    const cleanKey = key.trim()
    if (cleanKey) out[cleanKey] = val
  }
  return Object.keys(out).length > 0 ? out : undefined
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
