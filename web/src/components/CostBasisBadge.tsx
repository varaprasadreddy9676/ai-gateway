import { Badge } from './Badge'

export interface CostBasisBadgeProps {
  basis?: string | null
  source?: string | null
}

export function formatNullableCost(costMicros?: number | null, costUsd?: number | null): string {
  const usd =
    typeof costMicros === 'number' && Number.isFinite(costMicros) && costMicros >= 0
      ? costMicros / 1_000_000
      : typeof costUsd === 'number' && Number.isFinite(costUsd) && costUsd >= 0
        ? costUsd
        : null
  if (usd === null) return '—'
  if (usd > 0 && usd < 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(2)}`
}

export function CostBasisBadge({ basis, source }: CostBasisBadgeProps) {
  const b = (basis || 'unknown').toLowerCase()
  switch (b) {
    case 'provider_reported':
      return (
        <Badge size="sm" variant="success" title={source ? `Source: ${source}` : undefined}>
          provider reported
        </Badge>
      )
    case 'computed':
      return (
        <Badge
          size="sm"
          variant="neutral"
          title={source ? `Computed from model prices (${source})` : 'Computed from model prices'}
        >
          computed
        </Badge>
      )
    case 'subscription':
      return (
        <Badge
          size="sm"
          variant="info"
          title="No per-token charge recorded"
        >
          subscription / not metered
        </Badge>
      )
    default:
      return (
        <Badge size="sm" variant="neutral" title={source ? `Source: ${source}` : 'Cost not recorded'}>
          unknown
        </Badge>
      )
  }
}
