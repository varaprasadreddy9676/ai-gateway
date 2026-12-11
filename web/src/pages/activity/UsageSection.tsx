import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Activity, ArrowRight, BarChart3, CheckCircle2, Coins, Play, Route as RouteIcon } from 'lucide-react'
import {
  createApi,
  type Account,
  type ActivityBucket,
  type Application,
  type ProfileUsage,
  type RequestRow,
} from '../../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  ProviderMark,
  SegmentedControl,
  Select,
  Skeleton,
  SkeletonList,
  StatCard,
  formatNullableCost,
} from '../../components'
import { useAuth } from '../../app/AuthContext'
import { ModelPricesSheet } from './ModelPricesSheet'
import { getAdminToken } from '../../lib/auth'
import { engineLabel } from '../../lib/engines'
import {
  asArray,
  asRecord,
  computeRangeBounds,
  formatCachedTokens,
  formatCompactNumber,
  formatCostUsd,
  formatDuration,
  formatSuccessRate,
  formatTokenPair,
  type DateRangePreset,
} from './format'
import type { ChartMetricMode } from './UsageAreaChart'

const UsageAreaChart = lazy(() => import('./UsageAreaChart'))

export interface UsageSectionProps {
  preset: DateRangePreset
  application?: string
  engine?: string
  apps: Application[]
  accounts: Account[]
  onViewProfileRequests?: (profile: string) => void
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

export function UsageSection({
  preset,
  application,
  engine,
  apps,
  accounts,
  onViewProfileRequests,
}: UsageSectionProps) {
  const { canManageBudgets } = useAuth()
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const [chartMode, setChartMode] = useState<ChartMetricMode>('requests')
  const [costBasisFilter, setCostBasisFilter] = useState('')
  const [pricesOpen, setPricesOpen] = useState(false)

  const { from, to, bucket } = useMemo(() => computeRangeBounds(preset), [preset])

  const filterParams = useMemo(() => {
    const qs = new URLSearchParams({ from, to })
    if (application) qs.set('application', application)
    if (engine) qs.set('engine', engine)
    if (costBasisFilter) qs.set('cost_basis', costBasisFilter)
    return qs.toString()
  }, [from, to, application, engine, costBasisFilter])

  const usageQuery = useQuery({
    queryKey: ['usage', preset, application ?? 'all', engine ?? 'all', costBasisFilter],
    queryFn: ({ signal }) => api.usage(`?${filterParams}`, signal),
  })

  const seriesQuery = useQuery({
    queryKey: ['activity-series', preset, application ?? 'all', engine ?? 'all'],
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams(filterParams)
      qs.set('bucket', bucket)
      return api.activitySeries(`?${qs.toString()}`, signal)
    },
  })

  const profileUsageQuery = useQuery({
    queryKey: ['profile-usage', from, to, application ?? '', engine ?? ''],
    queryFn: ({ signal }) => api.profileUsage(`?${filterParams}`, signal),
  })

  const requestsQuery = useQuery({
    queryKey: ['usage-requests', preset, application ?? 'all', engine ?? 'all'],
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams(filterParams)
      qs.set('limit', '200')
      return api.requests(`?${qs.toString()}`, signal)
    },
  })

  const profileRows: ProfileUsage[] = profileUsageQuery.data?.profiles ?? []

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
          label="Recorded cost"
          value={u ? formatNullableCost(u.cost_micros, u.cost_usd) : undefined}
          hint={
            u
              ? u.cost_micros === null || u.cost_micros === undefined
                ? 'Subscription / not metered or unknown'
                : 'Provider reported + computed (if configured)'
              : ''
          }
          loading={usageQuery.isLoading}
          icon={<Coins size={15} color="var(--accent-text)" aria-hidden="true" />}
        />
      </div>

      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 'var(--space-3)', flexWrap: 'wrap', marginBottom: 'var(--space-3)' }}>
        <div style={{ width: 240 }}>
          <Select
            label="Filter by cost basis"
            value={costBasisFilter}
            onChange={setCostBasisFilter}
            options={[
              { value: '', label: 'All cost bases' },
              { value: 'provider_reported', label: 'Provider reported' },
              { value: 'computed', label: 'Computed (price table)' },
              { value: 'subscription', label: 'Subscription / not metered' },
              { value: 'unknown', label: 'Unknown' },
            ]}
          />
        </div>
        <Button variant="secondary" size="sm" onClick={() => setPricesOpen(true)}>
          Model prices
        </Button>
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
            title="No usage reported for this window."
            description="Send a request in Playground or connect an application. Note: subscription CLI tasks may not report per-request token counts."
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

      <Card
        title="By profile"
        description="Requests, success rate, p50/p95 latency, tokens, prompt cache, and provider cost per routing profile."
      >
        {profileUsageQuery.error ? (
          <ErrorCard
            error={profileUsageQuery.error}
            title="Could not load profile usage"
            onRetry={() => void profileUsageQuery.refetch()}
          />
        ) : profileUsageQuery.isLoading ? (
          <SkeletonList rows={4} rowHeight={40} />
        ) : profileRows.length === 0 ? (
          <EmptyState
            icon={<RouteIcon size={20} />}
            title="No profile usage in range"
            description="No requests matched the selected time range or filters."
          />
        ) : (
          <div className="g-table-scroll">
            <table className="g-profile-usage-table">
              <thead>
                <tr>
                  <th>Profile</th>
                  <th className="is-num">Requests</th>
                  <th className="is-num">Success</th>
                  <th className="is-num">p50</th>
                  <th className="is-num">p95</th>
                  <th className="is-num">Tokens in/out</th>
                  <th className="is-num">Cached read/write</th>
                  <th className="is-num">Cost</th>
                  <th className="is-action">
                    <span className="g-sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {profileRows.map((row) => (
                  <tr key={row.profile}>
                    <td>
                      <span className="g-profile-usage-name">{row.profile}</span>
                    </td>
                    <td className="is-num g-mono">
                      {row.requests.toLocaleString()}
                      {row.failures > 0 && (
                        <span className="g-profile-usage-sub">
                          {row.failures.toLocaleString()} failed
                        </span>
                      )}
                    </td>
                    <td className="is-num g-mono">{formatSuccessRate(row.success_rate)}</td>
                    <td className="is-num g-mono">{formatDuration(row.p50_duration_ms)}</td>
                    <td className="is-num g-mono">{formatDuration(row.p95_duration_ms)}</td>
                    <td className="is-num g-mono">
                      {formatTokenPair(row.input_tokens, row.output_tokens)}
                    </td>
                    <td className="is-num g-mono">
                      {formatCachedTokens(row.cached_read_tokens, row.cached_write_tokens)}
                    </td>
                    <td className="is-num g-mono">{formatCostUsd(row.cost_usd)}</td>
                    <td className="is-action">
                      <Button
                        variant="ghost"
                        size="sm"
                        iconRight={<ArrowRight size={13} />}
                        onClick={() => onViewProfileRequests?.(row.profile)}
                      >
                        View requests
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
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

      <ModelPricesSheet
        open={pricesOpen}
        onOpenChange={setPricesOpen}
        api={api}
        canEdit={canManageBudgets}
      />
    </>
  )
}
