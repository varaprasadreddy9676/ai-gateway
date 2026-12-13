import { toast } from 'sonner'
import type { AdminTask } from '../../api'
import { getAdminToken } from '../../lib/auth'

export type DateRangePreset = '1h' | '24h' | '7d' | '30d'

export const DATE_RANGE_OPTIONS: { value: DateRangePreset; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
  { value: '30d', label: '30d' },
]

const PRESET_MS: Record<DateRangePreset, number> = {
  '1h': 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
}

export function parseDateRangePreset(raw: string | null | undefined): DateRangePreset {
  if (raw === '1h' || raw === '24h' || raw === '7d' || raw === '30d') return raw
  return '7d'
}

export function computeRangeBounds(preset: DateRangePreset): {
  from: string
  to: string
  bucket: 'hour' | 'day'
} {
  const to = new Date()
  const from = new Date(to.getTime() - PRESET_MS[preset])
  return {
    from: from.toISOString(),
    to: to.toISOString(),
    bucket: preset === '1h' || preset === '24h' ? 'hour' : 'day',
  }
}

export function formatRelativeTime(iso?: string | null): string {
  if (!iso) return '—'
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return '—'
  const diffMs = Date.now() - ts
  if (diffMs < 0) return 'just now'
  const sec = Math.floor(diffMs / 1000)
  if (sec < 10) return 'just now'
  if (sec < 60) return `${sec}s ago`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  const days = Math.floor(hr / 24)
  if (days < 30) return `${days}d ago`
  return new Date(ts).toLocaleDateString()
}

export function formatExactTime(iso?: string | null): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return ''
  return new Date(ts).toLocaleString()
}

export function formatDuration(ms?: number | null): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  const totalSec = Math.round(ms / 1000)
  const min = Math.floor(totalSec / 60)
  const sec = totalSec % 60
  return sec > 0 ? `${min}m ${sec}s` : `${min}m`
}

export function formatBytes(bytes?: number | null): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes)) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export function formatCompactNumber(n?: number | null): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return '—'
  if (Math.abs(n) < 1000) return Math.round(n).toLocaleString()
  if (Math.abs(n) < 1_000_000) return `${(n / 1000).toFixed(n >= 10_000 ? 0 : 1)}k`
  return `${(n / 1_000_000).toFixed(1)}M`
}

export function formatTokenPair(input?: number | null, output?: number | null): string {
  const hasIn = typeof input === 'number' && Number.isFinite(input)
  const hasOut = typeof output === 'number' && Number.isFinite(output)
  if (!hasIn && !hasOut) return '—'
  return `${hasIn ? formatCompactNumber(input) : '0'} / ${hasOut ? formatCompactNumber(output) : '0'}`
}

export function formatSuccessRate(rate?: number | null): string {
  if (rate === null || rate === undefined || !Number.isFinite(rate)) return '—'
  return `${(rate * 100).toFixed(1)}%`
}

export function formatCachedTokens(read?: number | null, write?: number | null): string {
  const readNum = typeof read === 'number' && Number.isFinite(read) ? read : 0
  const writeNum = typeof write === 'number' && Number.isFinite(write) ? write : 0
  if (readNum === 0 && writeNum === 0) return '—'
  return `${formatCompactNumber(readNum)} / ${formatCompactNumber(writeNum)}`
}

export function formatCostUsd(usd?: number | null): string {
  if (usd === null || usd === undefined || !Number.isFinite(usd)) return '—'
  if (usd !== 0 && Math.abs(usd) < 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(2)}`
}

export function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

export function asArray<T = Record<string, unknown>>(value: unknown): T[] {
  return Array.isArray(value) ? (value as T[]) : []
}

export function extractErrorMessage(err: unknown): string {
  if (!err || err === 'null') return ''
  if (typeof err === 'string') return err
  const rec = asRecord(err)
  if (typeof rec.message === 'string' && rec.message) return rec.message
  if (typeof rec.error === 'string' && rec.error) return rec.error
  try {
    const serialized = JSON.stringify(err)
    return serialized === '{}' || serialized === 'null' ? '' : serialized
  } catch {
    return String(err)
  }
}

export function extractErrorType(err: unknown): string {
  const rec = asRecord(err)
  if (typeof rec.type === 'string' && rec.type) return rec.type
  return typeof rec.error_code === 'string' && rec.error_code !== 'unknown' ? rec.error_code : ''
}

/** What an operator can do about a typed task error: where it failed, when to retry, next step. */
export function extractErrorGuidance(err: unknown): string[] {
  const rec = asRecord(err)
  const lines: string[] = []
  if (typeof rec.stage === 'string' && rec.stage) lines.push(`Failed during ${rec.stage.replaceAll('_', ' ')}.`)
  if (typeof rec.retry_after_seconds === 'number') {
    lines.push(`Gateway cooldown: retry in ${rec.retry_after_seconds}s. This is not a provider quota reset.`)
  } else if (rec.retryable === true) {
    lines.push('Safe to retry.')
  }
  if (typeof rec.recovery === 'string' && rec.recovery) lines.push(rec.recovery)
  return lines
}

export function humanizeToken(raw?: string | null, fallback = 'Unknown'): string {
  if (!raw) return fallback
  return raw.replaceAll('_', ' ').replace(/\b\w/g, (c) => c.toUpperCase())
}

export function normalizeAdminTask(raw: unknown): AdminTask {
  const d = asRecord(raw)
  const t = asRecord(d.task)
  return {
    ...(d as Partial<AdminTask>),
    ...(t as Partial<AdminTask>),
    events: asArray(d.events),
    result_summary: d.result_summary ?? t.result_summary,
    artifacts: asArray(d.artifacts ?? t.artifacts),
    attempts: asArray(d.attempts ?? t.attempts),
  } as AdminTask
}

export async function openOrDownloadTaskFile(
  path: string,
  name: string,
  download = false,
): Promise<void> {
  try {
    const token = getAdminToken()
    const res = await fetch(path, {
      credentials: 'include',
      headers: token ? { Authorization: `Bearer ${token}` } : undefined,
    })
    if (!res.ok) {
      throw new Error(`File request failed (${res.status})`)
    }
    const blob = await res.blob()
    const url = URL.createObjectURL(blob)
    if (download) {
      const a = document.createElement('a')
      a.href = url
      a.download = name || 'file'
      a.click()
    } else {
      window.open(url, '_blank', 'noopener')
    }
    window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
  } catch (err) {
    toast.error(err instanceof Error ? err.message : 'Could not open file')
  }
}

export async function copyToClipboard(text: string, label = 'Copied to clipboard'): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(label)
  } catch {
    toast.error('Could not copy to clipboard')
  }
}
