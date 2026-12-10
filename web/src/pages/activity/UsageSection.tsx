import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Activity, BarChart3, CheckCircle2, Clock, Coins, Play } from 'lucide-react'
import {
  createApi,
  type Account,
  type ActivityBucket,
  type Application,
  type RequestRow,
} from '../../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  ProviderMark,
  SegmentedControl,
  Skeleton,
  SkeletonList,
  StatCard,
} from '../../components'
import { getAdminToken } from '../../lib/auth'
import { engineLabel } from '../../lib/engines'
import {
  asArray,
  asRecord,
  computeRangeBounds,
  formatCompactNumber,
  formatDuration,
  formatTokenPair,
  type DateRangePreset,
} from './format'
import type { ChartMetricMode } from './UsageAreaChart'

const UsageAreaChart = lazy(() => import('./UsageAreaChart'))

export interface UsageSectionProps {
  preset: DateRangePreset
  apps: Application[]
  accounts: Account[]
}

interface TopItem {
  key: string
  label: string
  count: number
  sharePct: number
  icon?: ReactNode
}

function buildTopItems(
  rows: RequestRow[],
  getEntry: (r: RequestRow) => { key: string; label: string; icon?: ReactNode },
): TopItem[] {
  const counts = new Map<string, { label: string; count: number; icon?: ReactNode }>()
  for (const r of rows) {
    const entry = getEntry(r)
    const prev = counts.get(entry.key)
    if (prev) {
      prev.count += 1
    } else {
      counts.set(entry.key, { label: entry.label, count: 1, icon: entry.icon })
    }
  }
  const total = rows.length || 1
  return [...counts.entries()]
    .map(([key, value]) => ({
      key,
      label: value.label,
      count: value.count,
      sharePct: Math.round((value.count / total) * 100),
      icon: value.icon,
    }))
    .sort((a, b) => b.count - a.count)
    .slice(0, 6)
}

function TopBarListCard({
  title,
  subtitle,
  items,
  loading,
  error,
  onRetry,
}: {
  title: string
  subtitle: string
  items: TopItem[]
  loading: boolean
  error: unknown
  onRetry: () => void
}) {
  return (
    <Card title={title} description={subtitle}>
      {error ? (
        <ErrorCard error={error} onRetry={onRetry} />
      ) : loading ? (
        <SkeletonList rows={4} rowHeight={26} />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<BarChart3 size={18} />}
          title="No records in range"
          description="Requests in the selected time range will appear here."
        />
      ) : (
        <div className="g-bar-list">
          {items.map((item) => (
            <div key={item.key} className="g-bar-item">
              <div className="g-bar-item-head">
                <span className="g-bar-item-name" title={item.label}>
                  {item.icon}
                  <span>{item.label}</span>
                </span>
                <span className="g-bar-item-value">
                  {item.count.toLocaleString()} · {item.sharePct}%
                </span>
              </div>
              <div className="g-bar-track" aria-hidden="true">
                <div
                  className="g-bar-fill"
                  style={{ width: `${Math.max(item.sharePct, 4)}%` }}
                />
              </div>
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}

export function UsageSection({ preset, apps, accounts }: UsageSectionProps) {
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const [chartMode, setChartMode] = useState<ChartMetricMode>('requests')

  const usageQuery = useQuery({
    queryKey: ['usage', preset],
    queryFn: ({ signal }) => {
      const { from, to } = computeRangeBounds(preset)
      return api.usage(
        `?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
        signal,
      )
    },
  })

  const seriesQuery = useQuery({
    queryKey: ['activity-series', preset],
    queryFn: ({ signal }) => {
      const { from, to, bucket } = computeRangeBounds(preset)
      return api.activitySeries(
        `?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}&bucket=${bucket}`,
        signal,
      )
    },
  })

  const requestsQuery = useQuery({
    queryKey: ['usage-requests', preset],
    queryFn: ({ signal }) => {
      const { from, to } = computeRangeBounds(preset)
      return api.requests(
        `?limit=200&from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
        signal,
      )
    },
  })

  const buckets: ActivityBucket[] = useMemo(() => {
    const raw = seriesQuery.data
    if (Array.isArray(raw)) return raw
    const rec = asRecord(raw)
    const data = asArray<ActivityBucket>(rec.data)
    return data.length > 0 ? data : asArray<ActivityBucket>(rec.buckets)
  }, [seriesQuery.data])

  const granularity: 'hour' | 'day' = preset === '1h' || preset === '24h' ? 'hour' : 'day'

  const appNames = useMemo(() => new Map(apps.map((a) => [a.id, a.name])), [apps])
  const accountNames = useMemo(() => new Map(accounts.map((a) => [a.id, a.name])), [accounts])

  const reqRows = requestsQuery.data?.data ?? []

  const topApps = useMemo(
    () =>
      buildTopItems(reqRows, (r) => ({
        key: r.application_id || '__none__',
        label: r.application_id
          ? appNames.get(r.application_id) || 'Unknown app'
          : 'Unassigned',
      })),
    [reqRows, appNames],
  )

  const topAccounts = useMemo(
    () =>
      buildTopItems(reqRows, (r) => ({
        key: r.account_id || '__none__',
        label: r.account_id
          ? accountNames.get(r.account_id) || 'Unknown account'
          : 'Unassigned',
      })),
    [reqRows, accountNames],
  )

  const topProfiles = useMemo(
    () =>
      buildTopItems(reqRows, (r) => ({
        key: r.profile || '__none__',
        label: r.profile || 'Unknown profile',
      })),
    [reqRows],
  )

  const topEngines = useMemo(
    () =>
      buildTopItems(reqRows, (r) => ({
        key: r.engine || '__none__',
        label: r.engine ? engineLabel(r.engine) : 'Unknown engine',
        icon: r.engine ? <ProviderMark engine={r.engine} size="sm" /> : undefined,
      })),
    [reqRows],
  )

  const u = usageQuery.data
  const requestsCount = u?.requests ?? 0
  const failuresCount = u?.failures ?? 0
  const succeededCount = Math.max(0, requestsCount - failuresCount)
  const successRate =
    u && requestsCount > 0 ? (succeededCount / requestsCount) * 100 : null
  const avgDurationMs =
    u && requestsCount > 0 ? u.duration_ms / requestsCount : null

  const requestSparkline = buckets.map((b) => b.requests ?? 0)
  const tokenSparkline = buckets.map(
    (b) => (b.input_tokens ?? 0) + (b.output_tokens ?? 0),
  )

  const sampleNote = reqRows.length
    ? `Share of latest ${reqRows.length.toLocaleString()} requests in range`
    : 'No requests in selected range'

  return (
    <>
      {usageQuery.error && (
        <ErrorCard
          error={usageQuery.error}
          title="Could not load usage totals"
          onRetry={() => void usageQuery.refetch()}
        />
      )}

      <div className="g-usage-stats">
        <StatCard
          hero
          label="Requests"
          value={u?.requests}
          hint={
            u
              ? failuresCount > 0
                ? `${failuresCount.toLocaleString()} failed`
                : 'No failed requests'
              : 'All model & task calls'
          }
          sparkline={requestSparkline}
          loading={usageQuery.isLoading}
          icon={<Activity size={15} color="var(--accent-text)" aria-hidden="true" />}
        />

        <StatCard
          label="Success rate"
          value={successRate}
          formatValue={(n) => `${n.toFixed(1)}%`}
          hint={
            u
              ? requestsCount > 0
                ? `${succeededCount.toLocaleString()} succeeded`
                : 'No requests recorded'
              : ''
          }
          loading={usageQuery.isLoading}
          icon={<CheckCircle2 size={15} color="var(--success)" aria-hidden="true" />}
        />

        <StatCard
          label="Tokens (in / out)"
          value={
            u ? formatTokenPair(u.input_tokens, u.output_tokens) : undefined
          }
          hint={
            u
              ? `${formatCompactNumber(u.input_tokens)} in · ${formatCompactNumber(u.output_tokens)} out`
              : ''
          }
          sparkline={tokenSparkline}
          loading={usageQuery.isLoading}
          icon={<Coins size={15} color="var(--info)" aria-hidden="true" />}
        />

        <StatCard
          label="Average duration"
          value={avgDurationMs !== null ? formatDuration(avgDurationMs) : u ? '—' : undefined}
          hint={u ? `Total ${formatDuration(u.duration_ms)}` : ''}
          loading={usageQuery.isLoading}
          icon={<Clock size={15} color="var(--text-2)" aria-hidden="true" />}
        />
      </div>

      <Card
        title="Traffic over time"
        description={
          granularity === 'hour'
            ? 'Hourly volume across all applications and engines'
            : 'Daily volume across all applications and engines'
        }
        action={
          <SegmentedControl<ChartMetricMode>
            ariaLabel="Chart metric"
            value={chartMode}
            onChange={setChartMode}
            options={[
              { value: 'requests', label: 'Requests' },
              { value: 'tokens', label: 'Tokens' },
            ]}
          />
        }
      >
        {seriesQuery.error ? (
          <ErrorCard
            error={seriesQuery.error}
            title="Could not load time series"
            onRetry={() => void seriesQuery.refetch()}
          />
        ) : seriesQuery.isLoading ? (
          <Skeleton height={280} />
        ) : buckets.length === 0 ? (
          <EmptyState
            icon={<Activity size={20} />}
            title="No traffic recorded yet"
            description="Send a request in Playground or connect an application to see activity trends here."
            action={
              <Link to="/playground">
                <Button variant="secondary" size="sm" icon={<Play size={14} />}>
                  Open playground
                </Button>
              </Link>
            }
          />
        ) : (
          <Suspense fallback={<Skeleton height={280} />}>
            <UsageAreaChart
              buckets={buckets}
              granularity={granularity}
              mode={chartMode}
            />
          </Suspense>
        )}
      </Card>

      <div className="g-usage-tops">
        <TopBarListCard
          title="Top apps"
          subtitle={sampleNote}
          items={topApps}
          loading={requestsQuery.isLoading}
          error={requestsQuery.error}
          onRetry={() => void requestsQuery.refetch()}
        />
        <TopBarListCard
          title="Top accounts"
          subtitle={sampleNote}
          items={topAccounts}
          loading={requestsQuery.isLoading}
          error={requestsQuery.error}
          onRetry={() => void requestsQuery.refetch()}
        />
        <TopBarListCard
          title="Top profiles"
          subtitle={sampleNote}
          items={topProfiles}
          loading={requestsQuery.isLoading}
          error={requestsQuery.error}
          onRetry={() => void requestsQuery.refetch()}
        />
        <TopBarListCard
          title="Top engines"
          subtitle={sampleNote}
          items={topEngines}
          loading={requestsQuery.isLoading}
          error={requestsQuery.error}
          onRetry={() => void requestsQuery.refetch()}
        />
      </div>
    </>
  )
}
