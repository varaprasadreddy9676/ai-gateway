import { useEffect, useState, type ReactNode } from 'react'
import { useReducedMotion } from 'motion/react'
import { Badge, type BadgeVariant } from './Badge'
import { Card } from './Card'
import { Skeleton } from './Skeleton'
import { Sparkline } from './Sparkline'

export interface StatDelta {
  value: string
  tone?: 'success' | 'danger' | 'neutral'
}

export interface StatCardProps {
  label: string
  value?: number | string | null
  formatValue?: (n: number) => string
  hint?: string
  delta?: StatDelta
  sparkline?: number[]
  loading?: boolean
  hero?: boolean
  icon?: ReactNode
  className?: string
}

export function StatCard({
  label,
  value,
  formatValue = (n) => Math.round(n).toLocaleString(),
  hint,
  delta,
  sparkline,
  loading = false,
  hero = false,
  icon,
  className = '',
}: StatCardProps) {
  const reducedMotion = useReducedMotion()
  const isNumeric = typeof value === 'number' && Number.isFinite(value)
  const [displayNum, setDisplayNum] = useState<number>(isNumeric ? value : 0)

  useEffect(() => {
    if (!isNumeric) return
    if (reducedMotion) {
      setDisplayNum(value)
      return
    }
    const start = 0
    const end = value
    const durationMs = 420
    let raf = 0
    const began = performance.now()

    const tick = (now: number) => {
      const progress = Math.min(1, (now - began) / durationMs)
      const eased = 1 - Math.pow(1 - progress, 3)
      setDisplayNum(start + (end - start) * eased)
      if (progress < 1) raf = requestAnimationFrame(tick)
    }

    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [isNumeric, value, reducedMotion])

  const deltaVariant: BadgeVariant =
    delta?.tone === 'success' ? 'success' : delta?.tone === 'danger' ? 'danger' : 'neutral'

  const renderedValue = isNumeric
    ? formatValue(displayNum)
    : value === null || value === undefined || value === ''
      ? '—'
      : value

  return (
    <Card variant={hero ? 'hero-gradient' : 'plain'} className={className}>
      <div className="g-stat">
        <div className="g-stat-top">
          <span className="g-stat-label">{label}</span>
          {delta ? (
            <Badge variant={deltaVariant} size="sm">
              {delta.value}
            </Badge>
          ) : (
            icon
          )}
        </div>
        {loading ? (
          <Skeleton width={96} height={30} />
        ) : (
          <strong className="g-stat-value">{renderedValue}</strong>
        )}
        {(hint || (sparkline && sparkline.length > 1)) && (
          <div className="g-stat-foot">
            <span className="g-stat-hint">{hint ?? ''}</span>
            {sparkline && sparkline.length > 1 && <Sparkline data={sparkline} />}
          </div>
        )}
      </div>
    </Card>
  )
}
