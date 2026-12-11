import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useReducedMotion } from 'motion/react'
import { Activity, RefreshCw } from 'lucide-react'
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type { ObsWindow } from '../../api'
import {
  Badge,
  Button,
  Card,
  EmptyState,
  ErrorCard,
  SegmentedControl,
  Skeleton,
  Switch,
} from '../../components'
import { compactNumber } from '../../lib/format'
import { formatCostUsd, formatDuration } from '../activity/format'
import { formatRelativeTime, useApi } from './shared'

const WINDOW_OPTIONS: { value: ObsWindow; label: string; step: number }[] = [
  { value: '15m', label: '15m', step: 60 },
  { value: '1h', label: '1h', step: 60 },
  { value: '6h', label: '6h', step: 300 },
  { value: '24h', label: '24h', step: 900 },
  { value: '7d', label: '7d', step: 3600 },
]

type BreakdownGroup = 'app' | 'profile' | 'engine' | 'account'

type SortField = 'tasks' | 'failures' | 'p95_ms' | 'inflight' | 'cost_usd'

function formatTick(iso: unknown, window: ObsWindow): string {
  if (typeof iso !== 'string') return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  if (window === '7d') {
    return d.toLocaleDateString([], { month: 'short', day: 'numeric' })
  }
  return d.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit' })
}

export function ObservabilityPanel() {
  const api = useApi()
  const reducedMotion = Boolean(useReducedMotion())
  const [windowVal, setWindowVal] = useState<ObsWindow>('1h')
  const [autoRefresh, setAutoRefresh] = useState(true)
  const [groupBy, setGroupBy] = useState<BreakdownGroup>('app')
  const [sortField, setSortField] = useState<SortField>('tasks')
  const [sortDesc, setSortDesc] = useState(true)
  const [selectedRowKey, setSelectedRowKey] = useState<string | null>(null)

  const step = WINDOW_OPTIONS.find((w) => w.value === windowVal)?.step ?? 60
  const refetchInterval = autoRefresh ? 15000 : false

  const summaryQ = useQuery({
    queryKey: ['observability', 'summary', windowVal],
    queryFn: ({ signal }) => api.observabilitySummary(windowVal, signal),
    staleTime: 10000,
    refetchInterval,
  })
  const reqSeriesQ = useQuery({
    queryKey: ['observability', 'series', 'requests', windowVal, step],
    queryFn: ({ signal }) => api.observabilitySeries('requests', windowVal, step, signal),
    staleTime: 10000,
    refetchInterval,
  })
  const latSeriesQ = useQuery({
    queryKey: ['observability', 'series', 'latency', windowVal, step],
    queryFn: ({ signal }) => api.observabilitySeries('latency', windowVal, step, signal),
    staleTime: 10000,
    refetchInterval,
  })
  const taskSeriesQ = useQuery({
    queryKey: ['observability', 'series', 'tasks', windowVal, step],
    queryFn: ({ signal }) => api.observabilitySeries('tasks', windowVal, step, signal),
    staleTime: 10000,
    refetchInterval,
  })
  const queueSeriesQ = useQuery({
    queryKey: ['observability', 'series', 'queue_depth', windowVal, step],
    queryFn: ({ signal }) => api.observabilitySeries('queue_depth', windowVal, step, signal),
    staleTime: 10000,
    refetchInterval,
  })
  const breakdownQ = useQuery({
    queryKey: ['observability', 'breakdown', groupBy, windowVal],
    queryFn: ({ signal }) => api.observabilityBreakdown(groupBy, windowVal, signal),
    staleTime: 10000,
    refetchInterval,
  })

  const refreshAll = () => {
    void Promise.all([
      summaryQ.refetch(),
      reqSeriesQ.refetch(),
      latSeriesQ.refetch(),
      taskSeriesQ.refetch(),
      queueSeriesQ.refetch(),
      breakdownQ.refetch(),
    ])
  }

  const summary = summaryQ.data
  const anyLoading = summaryQ.isLoading && !summary
  const anyBackgroundError = Boolean(summary && (summaryQ.error || reqSeriesQ.error || breakdownQ.error))

  const sortedBreakdown = useMemo(() => {
    const rows = [...(breakdownQ.data?.items ?? [])]
    rows.sort((a, b) => {
      const av = a[sortField]
      const bv = b[sortField]
      return sortDesc ? bv - av : av - bv
    })
    return rows
  }, [breakdownQ.data, sortDesc, sortField])

  function toggleSort(field: SortField) {
    if (sortField === field) setSortDesc((prev) => !prev)
    else {
      setSortField(field)
      setSortDesc(true)
    }
  }

  return (
    <div className="g-stack">
      <Card
        title="Observability"
        description="Cluster throughput, error rate, queue latency, and per-entity breakdown."
        action={
          <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
            <SegmentedControl<ObsWindow>
              ariaLabel="Observability window"
              value={windowVal}
              onChange={(w) => {
                setWindowVal(w)
                setSelectedRowKey(null)
              }}
              options={WINDOW_OPTIONS.map((w) => ({ value: w.value, label: w.label }))}
            />
            <Switch
              checked={autoRefresh}
              onCheckedChange={setAutoRefresh}
              label="Auto 15s"
            />
            <Button
              size="sm"
              variant="secondary"
              icon={<RefreshCw size={13} className={summaryQ.isFetching ? 'g-spin' : undefined} />}
              onClick={refreshAll}
            >
              Refresh
            </Button>
          </div>
        }
      >
        <div className="g-stack">
          {summary && (
            <div className="g-row-between" style={{ flexWrap: 'wrap', gap: 'var(--space-2)' }}>
              <span className="g-hint-sm">
                Last updated {formatRelativeTime(summary.generated_at, 'just now')}
              </span>
              {anyBackgroundError && (
                <Badge size="sm" variant="warn">
                  stale — background refresh failed
                </Badge>
              )}
            </div>
          )}

          {summaryQ.error && !summary && (
            <ErrorCard
              title="Could not load observability summary"
              error={summaryQ.error}
              onRetry={refreshAll}
            />
          )}

          {anyLoading ? (
            <div className="g-three-col">
              {Array.from({ length: 6 }, (_, i) => (
                <Skeleton key={i} height={74} />
              ))}
            </div>
          ) : summary ? (
            <div className="g-three-col">
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Requests ({summary.window})</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {compactNumber(summary.requests.total)}
                </div>
              </div>
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Error rate</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {(summary.requests.error_rate * 100).toFixed(1)}% ({summary.requests.errors})
                </div>
              </div>
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Latency p95 / p50</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {formatDuration(summary.requests.p95_ms)} / {formatDuration(summary.requests.p50_ms)}
                </div>
              </div>
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Queue depth</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {summary.tasks.queued} queued (oldest {summary.queue.oldest_seconds}s)
                </div>
              </div>
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Workers online / stale</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {summary.workers.online} / {summary.workers.online + summary.workers.stale}
                </div>
              </div>
              <div className="g-kpi-tile" style={{ padding: 'var(--space-3)', borderRadius: 'var(--radius-md)', border: '1px solid var(--border)', background: 'var(--surface-2)' }}>
                <div className="g-detail-label">Accounts up / cooldown</div>
                <div className="g-kpi-value" style={{ fontSize: 'var(--text-xl)', fontWeight: 600 }}>
                  {summary.accounts.up} up · {summary.accounts.cooldown} cool · {summary.accounts.down} down
                </div>
              </div>
            </div>
          ) : null}

          {summary && summary.requests.total === 0 && summary.tasks.queued === 0 && summary.tasks.succeeded === 0 ? (
            <EmptyState
              icon={<Activity size={20} />}
              title="No requests in this window."
              description="Submit requests or widen the selected window to see series and breakdown data."
            />
          ) : (
            <div className="g-two-col">
              <Card title="Request throughput & errors" description="Total requests and failures per bucket.">
                <div style={{ width: '100%', height: 220 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <AreaChart data={reqSeriesQ.data?.points ?? []}>
                      <CartesianGrid strokeDasharray="3 3" stroke="var(--border-subtle)" />
                      <XAxis dataKey="at" tickFormatter={(v) => formatTick(v, windowVal)} tick={{ fontSize: 11 }} />
                      <YAxis allowDecimals={false} tick={{ fontSize: 11 }} />
                      <Tooltip />
                      <Area
                        type="monotone"
                        dataKey="requests"
                        name="Requests"
                        stroke="var(--accent)"
                        fill="var(--accent)"
                        fillOpacity={0.18}
                        isAnimationActive={!reducedMotion}
                      />
                      <Area
                        type="monotone"
                        dataKey="errors"
                        name="Errors"
                        stroke="var(--danger)"
                        fill="var(--danger)"
                        fillOpacity={0.22}
                        isAnimationActive={!reducedMotion}
                      />
                    </AreaChart>
                  </ResponsiveContainer>
                </div>
              </Card>

              <Card title="Latency (p50 / p95 ms)" description="Request duration percentiles over time.">
                <div style={{ width: '100%', height: 220 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <LineChart data={latSeriesQ.data?.points ?? []}>
                      <CartesianGrid strokeDasharray="3 3" stroke="var(--border-subtle)" />
                      <XAxis dataKey="at" tickFormatter={(v) => formatTick(v, windowVal)} tick={{ fontSize: 11 }} />
                      <YAxis tick={{ fontSize: 11 }} />
                      <Tooltip />
                      <Line type="monotone" dataKey="p95_ms" name="p95 (ms)" stroke="var(--warn)" dot={false} isAnimationActive={!reducedMotion} />
                      <Line type="monotone" dataKey="p50_ms" name="p50 (ms)" stroke="var(--accent)" dot={false} isAnimationActive={!reducedMotion} />
                    </LineChart>
                  </ResponsiveContainer>
                </div>
              </Card>

              <Card title="Task outcomes" description="Succeeded, failed, and cancelled tasks.">
                <div style={{ width: '100%', height: 220 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <BarChart data={taskSeriesQ.data?.points ?? []}>
                      <CartesianGrid strokeDasharray="3 3" stroke="var(--border-subtle)" />
                      <XAxis dataKey="at" tickFormatter={(v) => formatTick(v, windowVal)} tick={{ fontSize: 11 }} />
                      <YAxis allowDecimals={false} tick={{ fontSize: 11 }} />
                      <Tooltip />
                      <Bar dataKey="succeeded" stackId="a" name="Succeeded" fill="var(--success)" isAnimationActive={!reducedMotion} />
                      <Bar dataKey="failed" stackId="a" name="Failed" fill="var(--danger)" isAnimationActive={!reducedMotion} />
                      <Bar dataKey="cancelled" stackId="a" name="Cancelled" fill="var(--text-3)" isAnimationActive={!reducedMotion} />
                    </BarChart>
                  </ResponsiveContainer>
                </div>
              </Card>

              <Card title="Queue depth & oldest age (s)" description="Queued tasks waiting for workers.">
                <div style={{ width: '100%', height: 220 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <LineChart data={queueSeriesQ.data?.points ?? []}>
                      <CartesianGrid strokeDasharray="3 3" stroke="var(--border-subtle)" />
                      <XAxis dataKey="at" tickFormatter={(v) => formatTick(v, windowVal)} tick={{ fontSize: 11 }} />
                      <YAxis allowDecimals={false} tick={{ fontSize: 11 }} />
                      <Tooltip />
                      <Line type="monotone" dataKey="depth" name="Queued tasks" stroke="var(--accent)" dot={false} isAnimationActive={!reducedMotion} />
                      <Line type="monotone" dataKey="oldest_seconds" name="Oldest age (s)" stroke="var(--warn)" dot={false} isAnimationActive={!reducedMotion} />
                    </LineChart>
                  </ResponsiveContainer>
                </div>
              </Card>
            </div>
          )}

          <Card
            title="Breakdown"
            description="Aggregated requests, failures, p95 duration, inflight tasks, tokens, and cost."
            action={
              <SegmentedControl<BreakdownGroup>
                ariaLabel="Breakdown grouping"
                value={groupBy}
                onChange={(next) => {
                  setGroupBy(next)
                  setSelectedRowKey(null)
                }}
                options={[
                  { value: 'app', label: 'Apps' },
                  { value: 'profile', label: 'Profiles' },
                  { value: 'engine', label: 'Engines' },
                  { value: 'account', label: 'Accounts' },
                ]}
              />
            }
          >
            {sortedBreakdown.length === 0 ? (
              <EmptyState
                icon={<Activity size={18} />}
                title="No breakdown rows in this window."
                description="Requests recorded in this window will populate this table."
              />
            ) : (
              <div className="g-table-wrap">
                <table className="g-table" aria-label="Observability breakdown">
                  <thead>
                    <tr>
                      <th>Key</th>
                      <th>Label</th>
                      <th>
                        <button type="button" className="g-inline-link" style={{ border: 0, background: 'transparent', padding: 0, cursor: 'pointer', font: 'inherit' }} onClick={() => toggleSort('tasks')}>
                          Requests
                        </button>
                      </th>
                      <th>
                        <button type="button" className="g-inline-link" style={{ border: 0, background: 'transparent', padding: 0, cursor: 'pointer', font: 'inherit' }} onClick={() => toggleSort('failures')}>
                          Failures
                        </button>
                      </th>
                      <th>
                        <button type="button" className="g-inline-link" style={{ border: 0, background: 'transparent', padding: 0, cursor: 'pointer', font: 'inherit' }} onClick={() => toggleSort('p95_ms')}>
                          p95
                        </button>
                      </th>
                      <th>
                        <button type="button" className="g-inline-link" style={{ border: 0, background: 'transparent', padding: 0, cursor: 'pointer', font: 'inherit' }} onClick={() => toggleSort('inflight')}>
                          Inflight
                        </button>
                      </th>
                      <th>Tokens (in / out)</th>
                      <th>
                        <button type="button" className="g-inline-link" style={{ border: 0, background: 'transparent', padding: 0, cursor: 'pointer', font: 'inherit' }} onClick={() => toggleSort('cost_usd')}>
                          Cost
                        </button>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {sortedBreakdown.map((row) => (
                      <tr
                        key={row.key}
                        onClick={() => setSelectedRowKey((prev) => (prev === row.key ? null : row.key))}
                        style={{
                          cursor: 'pointer',
                          background: selectedRowKey === row.key ? 'var(--surface-3)' : undefined,
                        }}
                      >
                        <td className="g-mono">{row.key}</td>
                        <td>{row.label}</td>
                        <td className="g-mono">{row.tasks}</td>
                        <td className="g-mono">{row.failures}</td>
                        <td className="g-mono">{formatDuration(row.p95_ms)}</td>
                        <td className="g-mono">{row.inflight}</td>
                        <td className="g-mono">
                          {compactNumber(row.input_tokens)} / {compactNumber(row.output_tokens)}
                        </td>
                        <td className="g-mono">{formatCostUsd(row.cost_usd)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </div>
      </Card>
    </div>
  )
}
