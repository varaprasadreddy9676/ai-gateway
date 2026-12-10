function parseDate(input?: string | Date | null): Date | null {
  if (!input) return null
  const date = input instanceof Date ? input : new Date(input)
  return Number.isNaN(date.getTime()) ? null : date
}

export function relativeTime(input?: string | Date | null, now = Date.now()): string {
  const date = parseDate(input)
  if (!date) return '—'
  const diffSec = Math.round((date.getTime() - now) / 1000)
  const abs = Math.abs(diffSec)
  const suffix = diffSec <= 0 ? 'ago' : 'from now'

  if (abs < 45) return diffSec <= 0 ? 'just now' : 'in a moment'
  if (abs < 3600) return `${Math.round(abs / 60)} min ${suffix}`
  if (abs < 86400) return `${Math.round(abs / 3600)} hr ${suffix}`
  if (abs < 86400 * 30) return `${Math.round(abs / 86400)} d ${suffix}`
  return date.toLocaleDateString()
}

export function absoluteTime(input?: string | Date | null): string {
  const date = parseDate(input)
  if (!date) return ''
  return date.toLocaleString(undefined, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  })
}

export function duration(ms?: number | null): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  const totalSec = ms / 1000
  if (totalSec < 60) return `${totalSec.toFixed(totalSec < 10 ? 2 : 1)} s`
  const mins = Math.floor(totalSec / 60)
  const secs = Math.round(totalSec % 60)
  if (mins < 60) return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
  const hrs = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `${hrs}h ${remMins}m` : `${hrs}h`
}

const compactFormatter = new Intl.NumberFormat(undefined, {
  notation: 'compact',
  maximumFractionDigits: 1,
})

export function compactNumber(value?: number | null): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  if (Math.abs(value) < 1000) return Math.round(value).toLocaleString()
  return compactFormatter.format(value)
}

export function tokens(value?: number | null): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return `${compactNumber(value)} tok`
}
