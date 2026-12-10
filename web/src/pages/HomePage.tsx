import { useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import {
  Activity as ActivityIcon,
  ChevronRight,
  Play,
  ShieldCheck,
} from 'lucide-react'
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
import type { ActivityBucket, AdminTask, RequestRow } from '../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  PageHeader,
  ProviderMark,
  SegmentedControl,
  Skeleton,
  SkeletonList,
  StatCard,
  StatusPill,
  ThinkingOrb,
} from '../components'
import { engineLabel } from '../lib/engines'
import { RequestDetailSheet } from './activity/RequestDetailSheet'
import { ConnectAccountSheet } from './accounts/ConnectAccountSheet'
import { SetupChecklist } from './system/SetupChecklist'
import {
  countBusySlots,
  extractArray,
  formatDateTime,
  formatDuration,
  formatRelativeTime,
  isAccountConnected,
  useApi,
} from './system/shared'
import './home-accounts-system.css'

const POLL_MS = 10_000

interface ActivityFeedItem {
  key: string
  taskId?: string
  requestId?: number
  profile: string
  appName: string
  status: string
  timestamp: string
  durationMs: number | null
}

interface ChartPoint {
  label: string
  fullTime: string
  succeeded: number
  failed: number
}

interface TooltipPayloadItem {
  name?: string
  value?: number
  color?: string
}

function ActivityTooltip({
  active,
  payload,
}: {
  active?: boolean
  payload?: TooltipPayloadItem[]
}) {
  if (!active || !payload?.length) return null
  const first = payload[0] as TooltipPayloadItem & { payload?: ChartPoint }
  const point = first?.payload
  return (
    <div className="g-chart-tooltip">
      {point?.fullTime && <div className="g-chart-tooltip-title">{point.fullTime}</div>}
      {payload.map((entry) => (
        <div key={entry.name} className="g-chart-tooltip-row">
          <span>
            <span
              className="g-chart-tooltip-dot"
              style={{ background: entry.color }}
              aria-hidden="true"
            />
            {entry.name}
          </span>
          <strong>{(entry.value ?? 0).toLocaleString()}</strong>
        </div>
      ))}
    </div>
  )
}

function startOfLocalDayIso(): string {
  const d = new Date()
  d.setHours(0, 0, 0, 0)
  return d.toISOString()
}

export function HomePage() {
  const api = useApi()
  const [range, setRange] = useState<'24h' | '7d'>('24h')
  const [connectOpen, setConnectOpen] = useState(false)
  const [selectedRequest, setSelectedRequest] = useState<RequestRow | null>(null)

  const todayKey = new Date().toISOString().slice(0, 10)

  const accounts = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
    refetchInterval: POLL_MS,
  })

  const apps = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })

  const profiles = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
  })

  const requests = useQuery({
    queryKey: ['requests', 'home'],
    queryFn: ({ signal }) => api.requests('?limit=6', signal),
    refetchInterval: POLL_MS,
  })

  const tasks = useQuery({
    queryKey: ['admin-tasks', 'home'],
    queryFn: ({ signal }) => api.tasks('?limit=25', signal),
    refetchInterval: POLL_MS,
    retry: false,
  })

  const overview = useQuery({
    queryKey: ['admin-overview', 'today', todayKey],
    queryFn: ({ signal }) => {
      const from = startOfLocalDayIso()
      const to = new Date().toISOString()
      return api.overview(
        `?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
        signal,
      )
    },
    refetchInterval: POLL_MS,
    retry: false,
  })

  const series = useQuery({
    queryKey: ['activity-series', 'home', range],
    queryFn: ({ signal }) => {
      const to = new Date()
      const from = new Date(to)
      if (range === '24h') {
        from.setHours(from.getHours() - 24)
      } else {
        from.setDate(from.getDate() - 7)
      }
      const bucket = range === '24h' ? 'hour' : 'day'
      return api.activitySeries(
        `?from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}&bucket=${bucket}`,
        signal,
      )
    },
    refetchInterval: POLL_MS,
    retry: false,
  })

  const accountList = accounts.data ?? []
  const appList = apps.data ?? []
  const profileList = profiles.data ?? []
  const requestRows: RequestRow[] = requests.data?.data ?? []
  const taskRows = useMemo(
    () => extractArray<AdminTask>(tasks.data, ['data', 'tasks']),
    [tasks.data],
  )

  const hasConnectedAccount = accountList.some(isAccountConnected)
  const hasApp = appList.length > 0
  const hasProfile = profileList.length > 0
  const hasRequest =
    requestRows.length > 0 || taskRows.length > 0 || (overview.data?.requests ?? 0) > 0

  const setupComplete = hasConnectedAccount && hasApp && hasProfile && hasRequest

  const initialLoading =
    accounts.isLoading || apps.isLoading || profiles.isLoading || requests.isLoading

  const primaryError = [accounts.error, apps.error, profiles.error, requests.error].find(Boolean)

  const buckets = useMemo(
    () => extractArray<ActivityBucket>(series.data, ['data', 'buckets']),
    [series.data],
  )

  const chartData: ChartPoint[] = useMemo(
    () =>
      buckets.map((b) => {
        const rawTime = b.bucket ?? b.timestamp ?? ''
        const d = rawTime ? new Date(rawTime) : null
        const valid = d && !Number.isNaN(d.getTime())
        const label = valid
          ? range === '24h'
            ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
            : d.toLocaleDateString([], { month: 'short', day: 'numeric' })
          : rawTime
        const fullTime = valid ? d.toLocaleString() : rawTime
        const reqCount = b.requests ?? 0
        const failCount = b.failures ?? 0
        return {
          label,
          fullTime,
          succeeded: Math.max(0, reqCount - failCount),
          failed: Math.max(0, failCount),
        }
      }),
    [buckets, range],
  )

  const requestsSparkline = useMemo(
    () => buckets.map((b) => b.requests ?? 0),
    [buckets],
  )

  const successSparkline = useMemo(() => {
    const anyTraffic = buckets.some((b) => (b.requests ?? 0) > 0)
    if (!anyTraffic) return []
    return buckets.map((b) => {
      const total = b.requests ?? 0
      const fail = b.failures ?? 0
      return total > 0 ? Math.round(((total - fail) / total) * 100) : 100
    })
  }, [buckets])

  const appNameMap = useMemo(() => {
    const map = new Map<string, string>()
    for (const app of appList) map.set(app.id, app.name)
    return map
  }, [appList])

  const recentFeed: ActivityFeedItem[] = useMemo(() => {
    const seenTaskIds = new Set<string>()
    const items: ActivityFeedItem[] = []

    for (const t of taskRows) {
      seenTaskIds.add(t.id)
      const ts = t.started_at || t.created_at || ''
      items.push({
        key: `task-${t.id}`,
        taskId: t.id,
        profile: t.profile,
        appName:
          (t.application_id ? appNameMap.get(t.application_id) : undefined) ||
          (t.application ? appNameMap.get(t.application) || t.application : undefined) ||
          'Unknown app',
        status: t.status,
        timestamp: ts,
        durationMs: t.duration_ms ?? null,
      })
    }

    for (const r of requestRows) {
      if (r.task_id && seenTaskIds.has(r.task_id)) continue
      items.push({
        key: `req-${r.id}`,
        taskId: r.task_id ?? undefined,
        requestId: r.id,
        profile: r.profile,
        appName:
          (r.application_id ? appNameMap.get(r.application_id) : undefined) || 'Unknown app',
        status: r.status,
        timestamp: r.started_at,
        durationMs: r.duration_ms,
      })
    }

    items.sort((a, b) => {
      const ta = a.timestamp ? new Date(a.timestamp).getTime() : 0
      const tb = b.timestamp ? new Date(b.timestamp).getTime() : 0
      return tb - ta
    })

    return items.slice(0, 6)
  }, [appNameMap, requestRows, taskRows])

  const runningCount = useMemo(
    () => taskRows.filter((t) => t.status === 'running').length,
    [taskRows],
  )
  const queuedCount = useMemo(
    () => taskRows.filter((t) => t.status === 'queued').length,
    [taskRows],
  )

  const todayRequests =
    overview.data?.requests ??
    (range === '24h' ? buckets.reduce((sum, b) => sum + (b.requests ?? 0), 0) : null)
  const todayFailures =
    overview.data?.failures ??
    (range === '24h' ? buckets.reduce((sum, b) => sum + (b.failures ?? 0), 0) : 0)

  const successRateDisplay = useMemo(() => {
    if (overview.data?.success_rate !== null && overview.data?.success_rate !== undefined) {
      const pct =
        overview.data.success_rate <= 1
          ? overview.data.success_rate * 100
          : overview.data.success_rate
      return `${pct.toFixed(1)}%`
    }
    if (todayRequests && todayRequests > 0) {
      const pct = ((todayRequests - todayFailures) / todayRequests) * 100
      return `${pct.toFixed(1)}%`
    }
    return '—'
  }, [overview.data?.success_rate, todayFailures, todayRequests])

  const activeNow =
    (overview.data?.active_tasks ?? runningCount) + (overview.data?.queued_tasks ?? queuedCount)
  const activeHint = `${overview.data?.active_tasks ?? runningCount} running · ${overview.data?.queued_tasks ?? queuedCount} queued`
  const connectedAccountsCount =
    overview.data?.connected_accounts ?? accountList.filter(isAccountConnected).length

  if (initialLoading) {
    return (
      <>
        <PageHeader
          title="Home"
          description="Live overview of gateway traffic, connected accounts, and recent activity."
        />
        <div className="g-stat-grid">
          {Array.from({ length: 4 }, (_, i) => (
            <Card key={i}>
              <Skeleton width={90} height={14} />
              <div style={{ marginTop: 10 }}>
                <Skeleton width={70} height={30} />
              </div>
              <div style={{ marginTop: 12 }}>
                <Skeleton width="100%" height={20} />
              </div>
            </Card>
          ))}
        </div>
        <Card>
          <SkeletonList rows={4} rowHeight={48} />
        </Card>
      </>
    )
  }

  if (primaryError) {
    return (
      <>
        <PageHeader
          title="Home"
          description="Live overview of gateway traffic, connected accounts, and recent activity."
        />
        <ErrorCard
          error={primaryError}
          onRetry={() => {
            void accounts.refetch()
            void apps.refetch()
            void profiles.refetch()
            void requests.refetch()
          }}
        />
      </>
    )
  }

  if (!setupComplete) {
    return (
      <>
        <PageHeader
          title="Home"
          description="Set up your gateway in four steps to start routing requests."
        />
        <SetupChecklist
          hasConnectedAccount={hasConnectedAccount}
          hasApp={hasApp}
          hasProfile={hasProfile}
          hasRequest={hasRequest}
          accountsCount={accountList.length}
          appsCount={appList.length}
          profilesCount={profileList.length}
          onOpenConnectAccount={() => setConnectOpen(true)}
        />
        <ConnectAccountSheet open={connectOpen} onOpenChange={setConnectOpen} />
      </>
    )
  }

  return (
    <>
      <PageHeader
        title="Home"
        description="Live overview of gateway traffic, connected accounts, and recent activity."
        action={
          <Link to="/playground">
            <Button variant="primary" icon={<Play size={15} />}>
              Open playground
            </Button>
          </Link>
        }
      />

      <div className="g-stat-grid">
        <StatCard
          label="Requests today"
          value={todayRequests}
          hint={todayFailures > 0 ? `${todayFailures} failed today` : 'Updated every 10s'}
          sparkline={requestsSparkline}
        />
        <StatCard
          label="Success rate"
          value={successRateDisplay}
          hint={
            todayRequests && todayRequests > 0
              ? `${Math.max(0, todayRequests - todayFailures)} of ${todayRequests} succeeded`
              : 'No traffic today'
          }
          sparkline={successSparkline}
        />
        <StatCard
          label="Active now"
          value={activeNow}
          hint={activeHint}
          icon={
            activeNow > 0 ? (
              <ThinkingOrb state="working" size={20} aria-hidden="true" />
            ) : undefined
          }
        />
        <StatCard
          label="Accounts connected"
          value={connectedAccountsCount}
          hint={`of ${accountList.length} configured`}
        />
      </div>

      <Card
        title="Request activity"
        description={
          range === '24h'
            ? 'Succeeded and failed requests over the last 24 hours.'
            : 'Succeeded and failed requests over the last 7 days.'
        }
        action={
          <SegmentedControl<'24h' | '7d'>
            ariaLabel="Activity window"
            value={range}
            onChange={setRange}
            options={[
              { value: '24h', label: '24h' },
              { value: '7d', label: '7d' },
            ]}
          />
        }
      >
        {series.isLoading ? (
          <Skeleton height={240} />
        ) : series.error ? (
          <ErrorCard
            title="Activity chart unavailable"
            error={series.error}
            onRetry={() => void series.refetch()}
          />
        ) : chartData.length > 0 ? (
          <div className="g-chart-wrap">
            <ResponsiveContainer width="100%" height={240}>
              <AreaChart data={chartData} margin={{ top: 8, right: 8, bottom: 0, left: -12 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                <XAxis
                  dataKey="label"
                  stroke="var(--text-3)"
                  fontSize={11}
                  tickLine={false}
                  axisLine={false}
                  minTickGap={24}
                />
                <YAxis
                  allowDecimals={false}
                  stroke="var(--text-3)"
                  fontSize={11}
                  tickLine={false}
                  axisLine={false}
                  width={40}
                />
                <Tooltip content={<ActivityTooltip />} />
                <Legend verticalAlign="top" align="right" height={30} />
                <Area
                  type="monotone"
                  dataKey="succeeded"
                  name="Succeeded"
                  stroke="var(--success-mark)"
                  fill="var(--success-mark)"
                  fillOpacity={0.14}
                  strokeWidth={2}
                  isAnimationActive={false}
                />
                <Area
                  type="monotone"
                  dataKey="failed"
                  name="Failed"
                  stroke="var(--danger-mark)"
                  fill="var(--danger-mark)"
                  fillOpacity={0.12}
                  strokeWidth={2}
                  isAnimationActive={false}
                />
              </AreaChart>
            </ResponsiveContainer>
          </div>
        ) : (
          <EmptyState
            icon={<ActivityIcon size={20} />}
            title="No request activity in this range"
            description="Send a request in the playground or from a connected app to see live traffic."
            action={
              <Link to="/playground">
                <Button variant="secondary" size="sm">
                  Open playground
                </Button>
              </Link>
            }
          />
        )}
      </Card>

      <div className="g-two-col">
        <Card
          title="Accounts"
          description="Live connection state and busy slots across configured accounts."
          action={
            <Link to="/accounts">
              <Button variant="ghost" size="sm" iconRight={<ChevronRight size={14} />}>
                View all
              </Button>
            </Link>
          }
        >
          {accountList.length > 0 ? (
            <div className="g-list">
              {accountList.map((account) => {
                const busySlots = countBusySlots(taskRows, account)
                return (
                  <Link
                    key={account.id}
                    to="/accounts/$accountId"
                    params={{ accountId: account.id }}
                    className="g-list-row g-list-row-clickable"
                  >
                    <div className="g-list-row-main">
                      <ProviderMark engine={account.engine} size="sm" />
                      <div className="g-list-row-text">
                        <span className="g-list-row-title">{account.name}</span>
                        <span className="g-list-row-sub">{engineLabel(account.engine)}</span>
                      </div>
                    </div>
                    <div className="g-list-row-meta">
                      <span className="g-slot-pill">
                        busy {busySlots}/{account.max_concurrency}
                      </span>
                      <StatusPill
                        status={account.health}
                        enabled={account.enabled}
                        detail={account.health_detail}
                      />
                    </div>
                  </Link>
                )
              })}
            </div>
          ) : (
            <EmptyState
              icon={<ShieldCheck size={20} />}
              title="No accounts connected"
              description="Connect a provider account to route requests."
              action={
                <Link to="/accounts">
                  <Button variant="secondary" size="sm">
                    Connect account
                  </Button>
                </Link>
              }
            />
          )}
        </Card>

        <Card
          title="Recent activity"
          description="Latest 6 gateway requests and tasks. Click any row to inspect its trace."
          action={
            <Link to="/activity">
              <Button variant="ghost" size="sm" iconRight={<ChevronRight size={14} />}>
                View all
              </Button>
            </Link>
          }
        >
          {recentFeed.length > 0 ? (
            <div className="g-list">
              {recentFeed.map((item) => {
                const content = (
                  <>
                    <div className="g-list-row-main">
                      <div className="g-list-row-text">
                        <span className="g-list-row-title">{item.profile}</span>
                        <span
                          className="g-list-row-sub"
                          title={formatDateTime(item.timestamp)}
                        >
                          {item.appName} · {formatRelativeTime(item.timestamp, 'Just now')}
                        </span>
                      </div>
                    </div>
                    <div className="g-list-row-meta">
                      <span className="g-slot-pill">{formatDuration(item.durationMs)}</span>
                      <StatusPill status={item.status} />
                    </div>
                  </>
                )

                if (item.taskId) {
                  return (
                    <Link
                      key={item.key}
                      to="/activity/tasks/$taskId"
                      params={{ taskId: item.taskId }}
                      className="g-list-row g-list-row-clickable"
                    >
                      {content}
                    </Link>
                  )
                }

                return (
                  <button
                    key={item.key}
                    type="button"
                    className="g-list-row g-list-row-btn g-list-row-clickable"
                    onClick={() => {
                      if (item.requestId !== undefined) {
                        const found = requestRows.find((r) => r.id === item.requestId) ?? null
                        setSelectedRequest(found)
                      }
                    }}
                  >
                    {content}
                  </button>
                )
              })}
            </div>
          ) : (
            <EmptyState
              icon={<ActivityIcon size={20} />}
              title="No activity yet"
              description="Requests and agent tasks will appear here as soon as traffic flows."
              action={
                <Link to="/playground">
                  <Button variant="secondary" size="sm">
                    Open playground
                  </Button>
                </Link>
              }
            />
          )}
        </Card>
      </div>

      <RequestDetailSheet
        request={selectedRequest}
        onClose={() => setSelectedRequest(null)}
        apps={appList}
        accounts={accountList}
      />
    </>
  )
}
