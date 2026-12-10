import { useId } from 'react'
import { Area, AreaChart, ResponsiveContainer } from 'recharts'

export interface SparklineProps {
  data: number[]
  color?: string
  height?: number
  className?: string
  ariaLabel?: string
}

export function Sparkline({
  data,
  color = 'var(--accent-text)',
  height = 36,
  className = '',
  ariaLabel,
}: SparklineProps) {
  const gradId = useId().replaceAll(':', '')
  const points = data.map((value, index) => ({ index, value }))

  return (
    <div
      className={['g-sparkline', className].filter(Boolean).join(' ')}
      style={{ height }}
      aria-label={ariaLabel}
      aria-hidden={ariaLabel ? undefined : true}
    >
      <ResponsiveContainer width="100%" height={height}>
        <AreaChart data={points} margin={{ top: 2, right: 2, bottom: 2, left: 2 }}>
          <defs>
            <linearGradient id={`spark-${gradId}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={color} stopOpacity={0.35} />
              <stop offset="100%" stopColor={color} stopOpacity={0} />
            </linearGradient>
          </defs>
          <Area
            type="monotone"
            dataKey="value"
            stroke={color}
            strokeWidth={1.75}
            fill={`url(#spark-${gradId})`}
            dot={false}
            isAnimationActive={false}
          />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  )
}
