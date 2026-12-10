import {
  AlertTriangle,
  Ban,
  CheckCircle2,
  Clock,
  HelpCircle,
  LoaderCircle,
  XCircle,
} from 'lucide-react'
import { healthLabel } from '../lib/engines'

export type KnownStatus =
  | 'up'
  | 'connected'
  | 'down'
  | 'expired'
  | 'unknown'
  | 'running'
  | 'queued'
  | 'succeeded'
  | 'failed'
  | 'cancelled'

export interface StatusPillProps {
  status?: KnownStatus | string | null
  enabled?: boolean
  label?: string
  detail?: string | null
  className?: string
}

type Presentation = {
  tone: 'success' | 'warn' | 'danger' | 'info' | 'neutral'
  label: string
  running?: boolean
  icon: 'check' | 'warn' | 'danger' | 'running' | 'queued' | 'cancelled' | 'unknown'
}

function resolveStatus(status?: string | null, enabled = true): Presentation {
  if (!enabled) return { tone: 'neutral', label: 'Disabled', icon: 'unknown' }
  const key = (status || 'unknown').toLowerCase().trim().replaceAll(' ', '_')

  if (key === 'running' || key === 'in_progress') {
    return { tone: 'info', label: 'Running', running: true, icon: 'running' }
  }
  if (key === 'queued' || key === 'pending' || key === 'waiting_for_user') {
    return { tone: 'warn', label: key === 'waiting_for_user' ? 'Waiting' : 'Queued', icon: 'queued' }
  }
  if (key === 'succeeded' || key === 'completed' || key === 'success') {
    return { tone: 'success', label: 'Succeeded', icon: 'check' }
  }
  if (key === 'failed') {
    return { tone: 'danger', label: 'Failed', icon: 'danger' }
  }
  if (key === 'cancelled' || key === 'canceled') {
    return { tone: 'neutral', label: 'Cancelled', icon: 'cancelled' }
  }

  const health = healthLabel(status, enabled)
  if (health.tone === 'success') return { tone: 'success', label: health.label, icon: 'check' }
  if (health.tone === 'danger') return { tone: 'danger', label: health.label, icon: 'danger' }
  if (health.tone === 'warn') return { tone: 'warn', label: health.label, icon: 'warn' }
  return { tone: 'neutral', label: health.label, icon: 'unknown' }
}

export function StatusPill({ status, enabled = true, label, detail, className = '' }: StatusPillProps) {
  const info = resolveStatus(status, enabled)
  const text = label ?? info.label

  const iconNode =
    info.icon === 'check' ? (
      <CheckCircle2 size={13} aria-hidden="true" />
    ) : info.icon === 'warn' ? (
      <AlertTriangle size={13} aria-hidden="true" />
    ) : info.icon === 'danger' ? (
      <XCircle size={13} aria-hidden="true" />
    ) : info.icon === 'running' ? (
      <LoaderCircle size={13} className="g-spin" aria-hidden="true" />
    ) : info.icon === 'queued' ? (
      <Clock size={13} aria-hidden="true" />
    ) : info.icon === 'cancelled' ? (
      <Ban size={13} aria-hidden="true" />
    ) : (
      <HelpCircle size={13} aria-hidden="true" />
    )

  return (
    <span
      className={['g-status-pill', `is-${info.tone}`, className].filter(Boolean).join(' ')}
      title={detail ?? undefined}
    >
      {info.running ? (
        <span className="g-status-dot is-running" aria-hidden="true" />
      ) : (
        iconNode
      )}
      <span>{text}</span>
    </span>
  )
}
