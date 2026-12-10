export type HealthPresentation = { value: string; label: string; tone: 'good' | 'bad' | 'warn' | 'muted' }

export function healthPresentation(status?: string, enabled = true): HealthPresentation {
  if (!enabled) return { value: 'disabled', label: 'Disabled', tone: 'muted' }
  const raw = (status || 'unknown').toLowerCase().replaceAll(' ', '_')
  const value = ({ up: 'connected', healthy: 'connected', ok: 'connected', down: 'down', offline: 'down', expired: 'expired', unknown: 'unknown', auth_required: 'authentication_required', unauthorized: 'authentication_required', rate_limited: 'rate_limited', cooldown: 'cooling_down' } as Record<string, string>)[raw] || raw
  const label = ({ connected: 'Connected', down: 'Down', expired: 'Sign-in expired', unknown: 'Not checked', authentication_required: 'Authentication required', rate_limited: 'Rate-limited', cooling_down: 'Cooling down', disabled: 'Disabled' } as Record<string, string>)[value] || value.replaceAll('_', ' ').replace(/\b\w/g, c => c.toUpperCase())
  const tone = value === 'connected' ? 'good' : value === 'down' ? 'bad' : value === 'unknown' || value === 'disabled' ? 'muted' : 'warn'
  return { value, label, tone }
}
