import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useSearch } from '@tanstack/react-router'
import { Activity, AudioLines, Clock, Coins, Image as ImageIcon, Play, RefreshCw, RotateCcw, Timer } from 'lucide-react'
import {
  createApi,
  type AdminTask,
  type RequestRow,
} from '../api'
import {
  Badge,
  Button,
  Card,
  CostBasisBadge,
  EmptyState,
  ErrorCard,
  PageHeader,
  ProviderMark,
  SegmentedControl,
  Select,
  SkeletonList,
  StatusPill,
  Switch,
  Tabs,
  formatNullableCost,
  type SelectOption,
  type TabItem,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { engineLabel } from '../lib/engines'
import { RequestDetailSheet } from './activity/RequestDetailSheet'
import { UsageSection } from './activity/UsageSection'
import {
  asArray,
  asRecord,
  computeRangeBounds,
  DATE_RANGE_OPTIONS,
  formatCachedTokens,
  formatDuration,
  formatExactTime,
  formatRelativeTime,
  formatTokenPair,
  parseDateRangePreset,
  type DateRangePreset,
} from './activity/format'
import './activity.css'

export type ActivityTab = 'requests' | 'tasks' | 'usage'

const PAGE_SIZE = 50
const POLL_INTERVAL_MS = 5000

const ACTIVITY_TAB_DESCRIPTIONS: Record<ActivityTab, string> = {
  requests:
    'Synchronous calls sent to /v1/chat/completions, /v1/embeddings, /v1/images/generations, and /v1/audio/transcriptions.',
  tasks: 'Asynchronous multi-step runs submitted to /v1/tasks with full timelines, files, and cancellation.',
  usage: 'Aggregated request counts, failures, and token totals across apps and accounts.',
}

const KIND_OPTIONS: SelectOption[] = [
  { value: 'all', label: 'All kinds' },
  { value: 'chat', label: 'Chat' },
  { value: 'image', label: 'Images' },
  { value: 'audio', label: 'Audio' },
  { value: 'embeddings', label: 'Embeddings' },
  { value: 'task', label: 'Tasks' },
]

const ACTIVITY_TABS: TabItem<ActivityTab>[] = [
  { value: 'requests', label: 'Requests' },
  { value: 'tasks', label: 'Agent tasks' },
  { value: 'usage', label: 'Usage' },
]

const STATUS_OPTIONS: SelectOption[] = [
  { value: 'all', label: 'All statuses' },
  { value: 'succeeded', label: 'Succeeded' },
  { value: 'failed', label: 'Failed' },
  { value: 'running', label: 'Running' },
  { value: 'queued', label: 'Queued' },
  { value: 'cancelled', label: 'Cancelled' },
  { value: 'timed_out', label: 'Timed out' },
]

interface ActivityFilters {
  kind: string
  status: string
  application: string
  account: string
  profile: string
  range: DateRangePreset
}

function readFiltersFromLocation(): ActivityFilters {
  if (typeof window === 'undefined') {
    return { kind: 'all', status: 'all', application: 'all', account: 'all', profile: 'all', range: '7d' }
  }
  const params = new URLSearchParams(window.location.search)
  return {
    kind: params.get('kind') || 'all',
    status: params.get('status') || 'all',
    application: params.get('application') || 'all',
    account: params.get('account') || 'all',
    profile: params.get('profile') || 'all',
    range: parseDateRangePreset(params.get('range')),
  }
}

function writeFiltersToUrl(tab: ActivityTab, filters: ActivityFilters): void {
  if (typeof window === 'undefined') return
  const params = new URLSearchParams()
  if (tab !== 'requests') params.set('tab', tab)
  if (filters.application !== 'all') params.set('application', filters.application)
  if (tab === 'requests' && filters.kind !== 'all') params.set('kind', filters.kind)
  if (tab !== 'usage') {
    if (filters.status !== 'all') params.set('status', filters.status)
    if (filters.account !== 'all') params.set('account', filters.account)
    if (filters.profile !== 'all') params.set('profile', filters.profile)
  }
  if (filters.range !== '7d') params.set('range', filters.range)
  const qs = params.toString()
  const nextUrl = `${window.location.pathname}${qs ? `?${qs}` : ''}${window.location.hash}`
  if (nextUrl !== `${window.location.pathname}${window.location.search}${window.location.hash}`) {
    window.history.replaceState(null, '', nextUrl)
  }
}

export function ActivityPage() {
  const search = useSearch({ from: '/activity' })
  const navigate = useNavigate()
  const tab: ActivityTab = search.tab ?? 'requests'

  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])

  const [filters, setFilters] = useState<ActivityFilters>(readFiltersFromLocation)
  const [live, setLive] = useState(true)
  const [selectedRequest, setSelectedRequest] = useState<RequestRow | null>(null)

  const updateFilters = useCallback(
    (patch: Partial<ActivityFilters>) => {
      setFilters((prev) => {
        const next = { ...prev, ...patch }
        writeFiltersToUrl(tab, next)
        return next
      })
    },
    [tab],
  )

  useEffect(() => {
    writeFiltersToUrl(tab, filters)
  }, [tab, filters])

  useEffect(() => {
    const onPopState = () => setFilters(readFiltersFromLocation())
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [])

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })
  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
  })
  const profilesQuery = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
  })

  const apps = appsQuery.data ?? []
  const accounts = accountsQuery.data ?? []
  const profiles = profilesQuery.data ?? []

  const appNames = useMemo(() => new Map(apps.map((a) => [a.id, a.name])), [apps])
  const accountNames = useMemo(() => new Map(accounts.map((a) => [a.id, a.name])), [accounts])

  const appOptions: SelectOption[] = useMemo(
    () => [
      { value: 'all', label: 'All apps' },
      ...apps.map((a) => ({ value: a.id, label: a.name })),
    ],
    [apps],
  )

  const accountOptions: SelectOption[] = useMemo(
    () => [
      { value: 'all', label: 'All accounts' },
      ...accounts.map((a) => ({ value: a.id, label: a.name })),
    ],
    [accounts],
  )

  const profileOptions: SelectOption[] = useMemo(() => {
    const base = profiles.map((p) => ({ value: p.name, label: p.name }))
    if (
      filters.profile !== 'all' &&
      !base.some((opt) => opt.value === filters.profile)
    ) {
      base.unshift({ value: filters.profile, label: filters.profile })
    }
    return [{ value: 'all', label: 'All profiles' }, ...base]
  }, [profiles, filters.profile])

  const filterKey = `${tab}:${filters.kind}:${filters.status}:${filters.application}:${filters.account}:${filters.profile}:${filters.range}`

  const requestsQuery = useInfiniteQuery({
    queryKey: [
      'requests',
      'activity',
      filters.application,
      filters.account,
      filters.profile,
      filters.range,
    ],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => {
      const { from, to } = computeRangeBounds(filters.range)
      const qs = new URLSearchParams({
        limit: String(PAGE_SIZE),
        offset: String(pageParam),
        from,
        to,
      })
      if (filters.application !== 'all') qs.set('application', filters.application)
      if (filters.account !== 'all') qs.set('account', filters.account)
      if (filters.profile !== 'all') qs.set('profile', filters.profile)
      return api.requests(`?${qs.toString()}`, signal)
    },
    getNextPageParam: (lastPage, allPages) =>
      lastPage.data.length === PAGE_SIZE ? allPages.length * PAGE_SIZE : undefined,
    enabled: tab === 'requests',
    refetchInterval: tab === 'requests' && live ? POLL_INTERVAL_MS : false,
  })

  const tasksQuery = useInfiniteQuery({
    queryKey: [
      'admin-tasks',
      'activity',
      filters.status,
      filters.application,
      filters.account,
      filters.profile,
      filters.range,
    ],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => {
      const { from, to } = computeRangeBounds(filters.range)
      const qs = new URLSearchParams({
        limit: String(PAGE_SIZE),
        offset: String(pageParam),
        from,
        to,
      })
      if (filters.status !== 'all') qs.set('status', filters.status)
      if (filters.application !== 'all') qs.set('application', filters.application)
      if (filters.account !== 'all') qs.set('account', filters.account)
      if (filters.profile !== 'all') qs.set('profile', filters.profile)
      return api.tasks(`?${qs.toString()}`, signal)
    },
    getNextPageParam: (lastPage, allPages) => {
      const rows = Array.isArray(lastPage)
        ? lastPage
        : asArray<AdminTask>(asRecord(lastPage).data ?? asRecord(lastPage).tasks)
      return rows.length === PAGE_SIZE ? allPages.length * PAGE_SIZE : undefined
    },
    enabled: tab === 'tasks',
    refetchInterval: tab === 'tasks' && live ? POLL_INTERVAL_MS : false,
  })

  const requestRows: RequestRow[] = useMemo(() => {
    const pages = requestsQuery.data?.pages ?? []
    const combined = pages.flatMap((p) => p.data)
    return combined.filter(
      (r) =>
        (filters.kind === 'all' || (r.kind || 'chat') === filters.kind) &&
        (filters.status === 'all' || r.status === filters.status) &&
        (filters.profile === 'all' || r.profile === filters.profile),
    )
  }, [requestsQuery.data, filters.kind, filters.status, filters.profile])

  const taskRows: AdminTask[] = useMemo(() => {
    const pages = tasksQuery.data?.pages ?? []
    return pages.flatMap((p) =>
      Array.isArray(p) ? p : asArray<AdminTask>(asRecord(p).data ?? asRecord(p).tasks),
    )
  }, [tasksQuery.data])

  // Track newly arrived rows across live polls for gentle entrance animation.
  const seenKeysRef = useRef<Set<string>>(new Set())
  const initializedKeyRef = useRef<string>('')
  const [freshRowIds, setFreshRowIds] = useState<Set<string>>(new Set())

  const visibleRowKeys = useMemo(() => {
    if (tab === 'requests') return requestRows.map((r) => `req:${r.id}`)
    if (tab === 'tasks') return taskRows.map((t) => `task:${t.id}`)
    return []
  }, [tab, requestRows, taskRows])

  useEffect(() => {
    if (tab === 'usage') return
    if (initializedKeyRef.current !== filterKey) {
      if (visibleRowKeys.length === 0) return
      seenKeysRef.current = new Set(visibleRowKeys)
      initializedKeyRef.current = filterKey
      setFreshRowIds(new Set())
      return
    }
    const newlySeen: string[] = []
    for (const key of visibleRowKeys) {
      if (!seenKeysRef.current.has(key)) {
        seenKeysRef.current.add(key)
        newlySeen.push(key)
      }
    }
    if (newlySeen.length > 0) {
      setFreshRowIds(new Set(newlySeen))
      const timer = window.setTimeout(() => setFreshRowIds(new Set()), 1400)
      return () => window.clearTimeout(timer)
    }
  }, [tab, filterKey, visibleRowKeys])

  const hasActiveFilters =
    filters.range !== '7d' ||
    filters.application !== 'all' ||
    (tab === 'requests' && filters.kind !== 'all') ||
    (tab !== 'usage' &&
      (filters.status !== 'all' ||
        filters.account !== 'all' ||
        filters.profile !== 'all'))

  function clearFilters() {
    const next: ActivityFilters = {
      kind: 'all',
      status: 'all',
      application: 'all',
      account: 'all',
      profile: 'all',
      range: '7d',
    }
    setFilters(next)
    writeFiltersToUrl(tab, next)
  }

  function handleTabChange(nextTab: ActivityTab) {
    void navigate({ to: '/activity', search: { tab: nextTab } }).then(() => {
      writeFiltersToUrl(nextTab, filters)
    })
  }

  const activeQuery = tab === 'requests' ? requestsQuery : tasksQuery

  return (
    <>
      <PageHeader
        title="Activity"
        description="Inspect model requests, agent task traces, and aggregated usage over time."
        action={
          tab !== 'usage' ? (
            <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)' }}>
              <div className="g-live-pill">
                <span
                  className={`g-live-dot${live ? ' is-on' : ''}`}
                  aria-hidden="true"
                />
                <Switch
                  checked={live}
                  onCheckedChange={setLive}
                  label="Live"
                />
              </div>
              <Button
                variant="secondary"
                size="sm"
                icon={
                  <RefreshCw
                    size={13}
                    className={activeQuery.isFetching ? 'g-spin' : undefined}
                  />
                }
                onClick={() => void activeQuery.refetch()}
                aria-label="Refresh activity"
              >
                Refresh
              </Button>
            </div>
          ) : undefined
        }
      />

      <Tabs
        items={ACTIVITY_TABS}
        value={tab}
        onChange={handleTabChange}
        ariaLabel="Activity sections"
      />

      <p className="g-field-hint" style={{ margin: '-8px 0 0' }}>
        {ACTIVITY_TAB_DESCRIPTIONS[tab]}
      </p>

      <div className="g-activity-toolbar" role="region" aria-label="Activity filters">
        <div className="g-activity-filters">
          {tab === 'requests' && (
            <Select
              label="Kind filter"
              className="g-filter-chip"
              value={filters.kind}
              onChange={(value) => updateFilters({ kind: value })}
              options={KIND_OPTIONS}
            />
          )}

          {tab !== 'usage' && (
            <Select
              label="Status filter"
              className="g-filter-chip"
              value={filters.status}
              onChange={(value) => updateFilters({ status: value })}
              options={STATUS_OPTIONS}
            />
          )}

          <Select
            label="Application filter"
            className="g-filter-chip"
            value={filters.application}
            onChange={(value) => updateFilters({ application: value })}
            options={appOptions}
          />

          {tab !== 'usage' && (
            <>
              <Select
                label="Account filter"
                className="g-filter-chip"
                value={filters.account}
                onChange={(value) => updateFilters({ account: value })}
                options={accountOptions}
              />
              <Select
                label="Profile filter"
                className="g-filter-chip"
                value={filters.profile}
                onChange={(value) => updateFilters({ profile: value })}
                options={profileOptions}
              />
            </>
          )}

          <SegmentedControl<DateRangePreset>
            ariaLabel="Date range preset"
            value={filters.range}
            onChange={(range) => updateFilters({ range })}
            options={DATE_RANGE_OPTIONS}
          />

          {hasActiveFilters && (
            <Button
              variant="ghost"
              size="sm"
              icon={<RotateCcw size={13} />}
              onClick={clearFilters}
            >
              Clear filters
            </Button>
          )}
        </div>
      </div>

      {tab === 'requests' && (
        <>
          {requestsQuery.error && (
            <ErrorCard
              error={requestsQuery.error}
              title="Could not load model requests"
              onRetry={() => void requestsQuery.refetch()}
            />
          )}

          <Card className="g-activity-list-card">
            {requestsQuery.isLoading ? (
              <div style={{ padding: 'var(--space-4)' }}>
                <SkeletonList rows={6} rowHeight={52} />
              </div>
            ) : requestRows.length === 0 ? (
              <EmptyState
                icon={<Activity size={20} />}
                title={
                  hasActiveFilters
                    ? 'No matching requests'
                    : 'No model requests yet'
                }
                description={
                  hasActiveFilters
                    ? 'Try clearing or widening your status, app, account, profile, or date filters.'
                    : 'Requests appear here as soon as an application calls the gateway or you run a prompt in Playground.'
                }
                action={
                  hasActiveFilters ? (
                    <Button variant="secondary" size="sm" onClick={clearFilters}>
                      Clear filters
                    </Button>
                  ) : (
                    <Link to="/playground">
                      <Button variant="primary" size="sm" icon={<Play size={14} />}>
                        Open playground
                      </Button>
                    </Link>
                  )
                }
              />
            ) : (
              <>
                <div className="g-activity-list" role="list" aria-label="Model requests">
                  {requestRows.map((row) => {
                    const appLabel = row.application_id
                      ? appNames.get(row.application_id) || 'Unknown app'
                      : 'Unassigned'
                    const accountLabel = row.account_id
                      ? accountNames.get(row.account_id) || 'Unknown account'
                      : 'Unassigned'
                    const isFresh = freshRowIds.has(`req:${row.id}`)
                    const exactTime = formatExactTime(row.started_at)

                    return (
                      <div
                        key={row.id}
                        role="listitem"
                        className={`g-activity-row-wrap${isFresh ? ' is-new' : ''}`}
                      >
                        <button
                          type="button"
                          className="g-activity-row"
                          onClick={() => setSelectedRequest(row)}
                          aria-label={`${row.profile} request, ${row.status}, ${appLabel}`}
                        >
                          <div className="g-activity-cell-status">
                            <StatusPill status={row.status} />
                          </div>

                          <div className="g-activity-cell-main">
                            <span className="g-activity-primary">
                              {row.profile}
                              {row.kind ? (
                                <>
                                  {' '}
                                  <Badge
                                    size="sm"
                                    variant={
                                      row.kind === 'image' || row.kind === 'audio'
                                        ? 'info'
                                        : 'neutral'
                                    }
                                  >
                                    {row.kind === 'image' && (
                                      <ImageIcon size={11} aria-hidden="true" />
                                    )}
                                    {row.kind === 'audio' && (
                                      <AudioLines size={11} aria-hidden="true" />
                                    )}
                                    <span>{row.kind}</span>
                                  </Badge>
                                </>
                              ) : null}
                            </span>
                            <span className="g-activity-secondary">{appLabel}</span>
                          </div>

                          <div className="g-activity-engine">
                            <ProviderMark engine={row.engine} size="sm" />
                            <div className="g-activity-cell-main">
                              <span className="g-activity-primary">{accountLabel}</span>
                              <span className="g-activity-secondary">
                                {row.engine ? engineLabel(row.engine) : 'Unknown engine'}
                                {row.model ? ` · ${row.model}` : ''}
                              </span>
                            </div>
                          </div>

                          <div className="g-activity-metrics">
                            {((row.cached_read_tokens ?? 0) > 0 ||
                              (row.cached_write_tokens ?? 0) > 0) && (
                              <span
                                className="g-activity-metric"
                                title="Cached read / write tokens"
                              >
                                <Badge size="sm" variant="info">
                                  Cache{' '}
                                  {formatCachedTokens(
                                    row.cached_read_tokens,
                                    row.cached_write_tokens,
                                  )}
                                </Badge>
                              </span>
                            )}
                            <span
                              className="g-activity-metric"
                              title={
                                row.kind === 'image' || row.kind === 'audio'
                                  ? 'Media request'
                                  : 'Input / Output tokens'
                              }
                            >
                              {row.kind === 'image' ? (
                                <>
                                  <ImageIcon size={12} aria-hidden="true" />
                                  <span>Image media</span>
                                </>
                              ) : row.kind === 'audio' ? (
                                <>
                                  <AudioLines size={12} aria-hidden="true" />
                                  <span>Audio media</span>
                                </>
                              ) : (
                                <>
                                  <Coins size={12} aria-hidden="true" />
                                  <span className="g-mono">
                                    {formatTokenPair(row.input_tokens, row.output_tokens)}
                                  </span>
                                </>
                              )}
                            </span>
                            <span className="g-activity-metric" title="Cost and basis">
                              <span className="g-mono">
                                {formatNullableCost(row.cost_micros, row.cost_usd)}
                              </span>
                              <CostBasisBadge basis={row.cost_basis} source={row.usage_source} />
                            </span>
                            <span className="g-activity-metric" title="Duration">
                              <Timer size={12} aria-hidden="true" />
                              <span className="g-mono">
                                {formatDuration(row.duration_ms)}
                              </span>
                            </span>
                            <span
                              className="g-activity-metric g-activity-metric-time"
                              title={exactTime}
                            >
                              <Clock size={12} aria-hidden="true" />
                              <span>{formatRelativeTime(row.started_at)}</span>
                            </span>
                          </div>
                        </button>
                      </div>
                    )
                  })}
                </div>

                <div className="g-activity-list-foot">
                  <span className="g-field-hint">
                    Showing {requestRows.length.toLocaleString()}{' '}
                    {requestRows.length === 1 ? 'request' : 'requests'}
                  </span>
                  {requestsQuery.hasNextPage && (
                    <Button
                      variant="secondary"
                      size="sm"
                      loading={requestsQuery.isFetchingNextPage}
                      onClick={() => void requestsQuery.fetchNextPage()}
                    >
                      Load more
                    </Button>
                  )}
                </div>
              </>
            )}
          </Card>

          <RequestDetailSheet
            request={selectedRequest}
            onClose={() => setSelectedRequest(null)}
            apps={apps}
            accounts={accounts}
          />
        </>
      )}

      {tab === 'tasks' && (
        <>
          {tasksQuery.error && (
            <ErrorCard
              error={tasksQuery.error}
              title="Could not load agent tasks"
              onRetry={() => void tasksQuery.refetch()}
            />
          )}

          <Card className="g-activity-list-card">
            {tasksQuery.isLoading ? (
              <div style={{ padding: 'var(--space-4)' }}>
                <SkeletonList rows={6} rowHeight={52} />
              </div>
            ) : taskRows.length === 0 ? (
              <EmptyState
                icon={<Activity size={20} />}
                title={
                  hasActiveFilters ? 'No matching tasks' : 'No agent tasks yet'
                }
                description={
                  hasActiveFilters
                    ? 'Try clearing or widening your status, app, account, profile, or date filters.'
                    : 'Submit an agent task from Playground or an application to inspect its trace here.'
                }
                action={
                  hasActiveFilters ? (
                    <Button variant="secondary" size="sm" onClick={clearFilters}>
                      Clear filters
                    </Button>
                  ) : (
                    <Link to="/playground">
                      <Button variant="primary" size="sm" icon={<Play size={14} />}>
                        Open playground
                      </Button>
                    </Link>
                  )
                }
              />
            ) : (
              <>
                <div className="g-activity-list" role="list" aria-label="Agent tasks">
                  {taskRows.map((task) => {
                    const appLabel =
                      (task.application_id
                        ? appNames.get(task.application_id)
                        : undefined) ||
                      (task.application
                        ? appNames.get(task.application) || task.application
                        : undefined) ||
                      'Unassigned'
                    const accountLabel =
                      (task.account_id
                        ? accountNames.get(task.account_id)
                        : undefined) ||
                      (task.account
                        ? accountNames.get(task.account) || task.account
                        : undefined) ||
                      (task.status === 'queued' ? 'Waiting for worker' : 'Unassigned')
                    const ts = task.started_at || task.created_at
                    const exactTime = formatExactTime(ts)
                    const summary = asRecord(task.result_summary)
                    const inTok =
                      typeof summary.input_tokens === 'number'
                        ? summary.input_tokens
                        : undefined
                    const outTok =
                      typeof summary.output_tokens === 'number'
                        ? summary.output_tokens
                        : undefined
                    const isFresh = freshRowIds.has(`task:${task.id}`)

                    return (
                      <div
                        key={task.id}
                        role="listitem"
                        className={`g-activity-row-wrap${isFresh ? ' is-new' : ''}`}
                      >
                        <Link
                          to="/activity/tasks/$taskId"
                          params={{ taskId: task.id }}
                          className="g-activity-row"
                          aria-label={`${task.profile} task, ${task.status}, ${appLabel}`}
                        >
                          <div className="g-activity-cell-status">
                            <StatusPill status={task.status} />
                          </div>

                          <div className="g-activity-cell-main">
                            <span className="g-activity-primary">{task.profile}</span>
                            <span className="g-activity-secondary">{appLabel}</span>
                          </div>

                          <div className="g-activity-engine">
                            <ProviderMark engine={task.engine} size="sm" />
                            <div className="g-activity-cell-main">
                              <span className="g-activity-primary">{accountLabel}</span>
                              <span className="g-activity-secondary">
                                {task.engine ? engineLabel(task.engine) : 'Pending engine'}
                              </span>
                            </div>
                          </div>

                          <div className="g-activity-metrics">
                            <span
                              className="g-activity-metric"
                              title="Input / Output tokens"
                            >
                              <Coins size={12} aria-hidden="true" />
                              <span className="g-mono">
                                {formatTokenPair(inTok, outTok)}
                              </span>
                            </span>
                            <span className="g-activity-metric" title="Duration">
                              <Timer size={12} aria-hidden="true" />
                              <span className="g-mono">
                                {task.status === 'running'
                                  ? 'Active'
                                  : formatDuration(task.duration_ms)}
                              </span>
                            </span>
                            <span
                              className="g-activity-metric g-activity-metric-time"
                              title={exactTime}
                            >
                              <Clock size={12} aria-hidden="true" />
                              <span>{formatRelativeTime(ts)}</span>
                            </span>
                          </div>
                        </Link>
                      </div>
                    )
                  })}
                </div>

                <div className="g-activity-list-foot">
                  <span className="g-field-hint">
                    Showing {taskRows.length.toLocaleString()}{' '}
                    {taskRows.length === 1 ? 'task' : 'tasks'}
                  </span>
                  {tasksQuery.hasNextPage && (
                    <Button
                      variant="secondary"
                      size="sm"
                      loading={tasksQuery.isFetchingNextPage}
                      onClick={() => void tasksQuery.fetchNextPage()}
                    >
                      Load more
                    </Button>
                  )}
                </div>
              </>
            )}
          </Card>
        </>
      )}

      {tab === 'usage' && (
        <UsageSection
          preset={filters.range}
          application={filters.application !== 'all' ? filters.application : undefined}
          apps={apps}
          accounts={accounts}
          onViewProfileRequests={(profileName) => {
            const next = { ...filters, profile: profileName }
            setFilters(next)
            void navigate({ to: '/activity', search: { tab: 'requests' } }).then(() => {
              writeFiltersToUrl('requests', next)
            })
          }}
        />
      )}
    </>
  )
}
