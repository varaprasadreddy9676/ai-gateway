import { useId } from 'react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  Legend,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type { ActivityBucket } from '../../api'
import { formatCompactNumber } from './format'

export type ChartMetricMode = 'requests' | 'tokens'

export interface UsageAreaChartProps {
  buckets: ActivityBucket[]
  granularity: 'hour' | 'day'
  mode: ChartMetricMode
}

interface ChartPoint {
  label: string
  fullTime: string
  requests: number
  failures: number
  inputTokens: number
  outputTokens: number
}

interface TooltipPayloadItem {
  name?: string
  value?: number
  color?: string
  payload?: ChartPoint
}

interface CustomTooltipProps {
  active?: boolean
  payload?: TooltipPayloadItem[]
  label?: string | number
}

function ChartTooltip({ active, payload, label }: CustomTooltipProps) {
  if (!active || !payload?.length) return null
  const title = payload[0]?.payload?.fullTime || String(label ?? '')
  return (
    <div className="g-chart-tooltip">
      <div className="g-chart-tooltip-title">{title}</div>
      {payload.map((entry, idx) => (
        <div key={`${entry.name ?? 'series'}-${idx}`} className="g-chart-tooltip-row">
          <span className="g-chart-tooltip-label">
            <span
              className="g-chart-tooltip-swatch"
              style={{ background: entry.color || 'var(--accent)' }}
            />
            <span>{entry.name}</span>
          </span>
          <strong className="g-mono">
            {typeof entry.value === 'number' ? entry.value.toLocaleString() : '0'}
          </strong>
        </div>
      ))}
    </div>
  )
}

function formatAxisTick(raw: string, granularity: 'hour' | 'day'): string {
  const date = new Date(raw)
  if (Number.isNaN(date.getTime())) return raw
  if (granularity === 'hour') {
    return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  }
  return date.toLocaleDateString([], { month: 'short', day: 'numeric' })
}

export default function UsageAreaChart({ buckets, granularity, mode }: UsageAreaChartProps) {
  const uid = useId().replaceAll(':', '')

  const data: ChartPoint[] = buckets.map((b) => {
    const rawTime = b.bucket || b.timestamp || ''
    const parsed = rawTime ? new Date(rawTime) : null
    const fullTime =
      parsed && !Number.isNaN(parsed.getTime()) ? parsed.toLocaleString() : rawTime
    return {
      label: rawTime ? formatAxisTick(rawTime, granularity) : '—',
      fullTime,
      requests: b.requests ?? 0,
      failures: b.failures ?? 0,
      inputTokens: b.input_tokens ?? 0,
      outputTokens: b.output_tokens ?? 0,
    }
  })

  return (
    <div className="g-usage-chart-box" aria-label="Usage activity chart">
      <ResponsiveContainer width="100%" height="100%">
        <AreaChart data={data} margin={{ top: 10, right: 12, left: 0, bottom: 0 }}>
          <defs>
            <linearGradient id={`grad-primary-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--dm-accent-mark)" stopOpacity={0.28} />
              <stop offset="100%" stopColor="var(--dm-accent-mark)" stopOpacity={0} />
            </linearGradient>
            <linearGradient id={`grad-danger-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--danger-mark)" stopOpacity={0.24} />
              <stop offset="100%" stopColor="var(--danger-mark)" stopOpacity={0} />
            </linearGradient>
            <linearGradient id={`grad-info-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--dm-merge)" stopOpacity={0.28} />
              <stop offset="100%" stopColor="var(--dm-merge)" stopOpacity={0} />
            </linearGradient>
          </defs>
          <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
          <XAxis
            dataKey="label"
            stroke="var(--text-3)"
            tick={{ fill: 'var(--text-3)', fontSize: 12 }}
            tickLine={false}
            axisLine={false}
            minTickGap={24}
          />
          <YAxis
            allowDecimals={false}
            stroke="var(--text-3)"
            tick={{ fill: 'var(--text-3)', fontSize: 12 }}
            tickLine={false}
            axisLine={false}
            width={44}
            tickFormatter={(v: number) => formatCompactNumber(v)}
          />
          <Tooltip content={<ChartTooltip />} />
          <Legend
            wrapperStyle={{ fontSize: '12px', color: 'var(--text-2)', paddingTop: '8px' }}
          />
          {mode === 'requests' ? (
            <>
              <Area
                type="monotone"
                dataKey="requests"
                name="Requests"
                stroke="var(--dm-accent-mark)"
                strokeWidth={2}
                fill={`url(#grad-primary-${uid})`}
                dot={false}
                activeDot={{ r: 4 }}
              />
              <Area
                type="monotone"
                dataKey="failures"
                name="Failed"
                stroke="var(--danger-mark)"
                strokeWidth={2}
                fill={`url(#grad-danger-${uid})`}
                dot={false}
                activeDot={{ r: 4 }}
              />
            </>
          ) : (
            <>
              <Area
                type="monotone"
                dataKey="inputTokens"
                name="Input tokens"
                stroke="var(--dm-accent-mark)"
                strokeWidth={2}
                fill={`url(#grad-primary-${uid})`}
                dot={false}
                activeDot={{ r: 4 }}
              />
              <Area
                type="monotone"
                dataKey="outputTokens"
                name="Output tokens"
                stroke="var(--dm-merge)"
                strokeWidth={2}
                fill={`url(#grad-info-${uid})`}
                dot={false}
                activeDot={{ r: 4 }}
              />
            </>
          )}
        </AreaChart>
      </ResponsiveContainer>
    </div>
  )
}
