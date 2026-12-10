import { useMemo } from 'react'
import { createApi, type Account, type AdminTask } from '../../api'
import { getAdminToken } from '../../lib/auth'

export function useApi() {
  const token = getAdminToken()
  return useMemo(() => createApi(token), [token])
}

export function isAccountConnected(account: Pick<Account, 'enabled' | 'health'>): boolean {
  if (!account.enabled) return false
  const raw = (account.health || '').toLowerCase().trim()
  return raw === 'up' || raw === 'healthy' || raw === 'connected' || raw === 'ok'
}

export function formatRelativeTime(iso?: string | null, fallback = 'Not checked'): string {
  if (!iso) return fallback
  const ms = new Date(iso).getTime()
  if (!Number.isFinite(ms)) return fallback
  const diffSec = Math.round((Date.now() - ms) / 1000)
  if (diffSec < 0) {
    const aheadSec = Math.abs(diffSec)
    if (aheadSec < 60) return 'in less than a min'
    const aheadMin = Math.round(aheadSec / 60)
    if (aheadMin < 60) return `in ${aheadMin} min`
    const aheadHr = Math.round(aheadMin / 60)
    if (aheadHr < 24) return `in ${aheadHr} hr`
    return `in ${Math.round(aheadHr / 24)} d`
  }
  if (diffSec < 45) return 'just now'
  const diffMin = Math.round(diffSec / 60)
  if (diffMin < 60) return `${diffMin} min ago`
  const diffHr = Math.round(diffMin / 60)
  if (diffHr < 24) return `${diffHr} hr ago`
  const diffDays = Math.round(diffHr / 24)
  if (diffDays < 30) return `${diffDays}d ago`
  return new Date(iso).toLocaleDateString()
}

export function formatDateTime(iso?: string | null, fallback = 'Not reported'): string {
  if (!iso) return fallback
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return fallback
  return d.toLocaleString()
}

export function formatDuration(ms?: number | null): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(1)} s`
  const min = Math.floor(sec / 60)
  const remSec = Math.round(sec % 60)
  return remSec > 0 ? `${min}m ${remSec}s` : `${min}m`
}

export function formatUptime(seconds?: number | null): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return 'Not reported'
  if (seconds < 60) return `${Math.max(0, Math.round(seconds))}s`
  const min = Math.floor(seconds / 60)
  if (min < 60) return `${min}m`
  const hr = Math.floor(min / 60)
  const remMin = min % 60
  if (hr < 24) return remMin > 0 ? `${hr}h ${remMin}m` : `${hr}h`
  const days = Math.floor(hr / 24)
  const remHr = hr % 24
  return remHr > 0 ? `${days}d ${remHr}h` : `${days}d`
}

export function authMethodLabel(method?: string | null): string {
  switch ((method || '').toLowerCase()) {
    case 'subscription':
      return 'Official sign-in'
    case 'api_key':
      return 'API key'
    case 'none':
      return 'No auth'
    default:
      return method ? method.replaceAll('_', ' ') : 'Unknown'
  }
}

export function serviceLabel(name: string): string {
  switch (name.toLowerCase()) {
    case 'gateway':
      return 'Gateway'
    case 'worker':
      return 'Worker'
    case 'postgres':
    case 'database':
      return 'Database'
    default:
      return name.charAt(0).toUpperCase() + name.slice(1)
  }
}

export function extractArray<T>(value: unknown, keys: string[] = ['data', 'buckets', 'tasks']): T[] {
  if (Array.isArray(value)) return value as T[]
  if (value && typeof value === 'object') {
    const record = value as Record<string, unknown>
    for (const key of keys) {
      if (Array.isArray(record[key])) return record[key] as T[]
    }
  }
  return []
}

export function countBusySlots(tasks: AdminTask[], account: Pick<Account, 'id' | 'name'>): number {
  let count = 0
  for (const t of tasks) {
    if (t.status !== 'running') continue
    if (t.account_id === account.id || t.account === account.name || t.account === account.id) {
      count += 1
    }
  }
  return count
}

export function hasFastSpeed(speeds?: { id: string }[]): boolean {
  return Boolean(speeds?.some((s) => s.id === 'fast' || s.id === 'priority'))
}
