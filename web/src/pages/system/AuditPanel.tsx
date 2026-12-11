import { useCallback, useEffect, useMemo, useState } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { Download, History, RefreshCw } from 'lucide-react'
import type { AuditEntry } from '../../api'
import {
  Badge,
  Button,
  Card,
  EmptyState,
  ErrorCard,
  Select,
  SkeletonList,
  StatusPill,
  TextInput,
} from '../../components'
import { AuditDetailSheet } from './AuditDetailSheet'
import { formatDateTime, formatRelativeTime, useApi } from './shared'

const ACTION_LABELS: Record<string, string> = {
  'admin.auth': 'Admin authentication',
  'account.create': 'Account created',
  'account.update': 'Account updated',
  'account.delete': 'Account deleted',
  'account.login.start': 'Sign-in started',
  'account.login.cancel': 'Sign-in cancelled',
  'account.test': 'Account check queued',
  'account.credentials.set': 'Credentials stored',
  'account.credentials.delete': 'Credentials cleared',
  'application.create': 'Application created',
  'application.update': 'Application updated',
  'application.delete': 'Application deleted',
  'app_key.create': 'API key issued',
  'app_key.update': 'API key limit updated',
  'app_key.revoke': 'API key revoked',
  'profile.create': 'Profile created',
  'profile.update': 'Profile updated',
  'profile.delete': 'Profile deleted',
  'application.accounts.update': 'Allowed accounts updated',
  'application.webhook.set': 'Webhook configured',
  'application.webhook.delete': 'Webhook removed',
  'budget.update': 'Budget updated',
  'settings.update': 'Settings updated',
}

function humanizeAction(action: string): string {
  return ACTION_LABELS[action] || action.replaceAll('.', ' ')
}

const STATUS_OPTIONS = [
  { value: 'all', label: 'All outcomes' },
  { value: 'success', label: 'Success' },
  { value: 'failure', label: 'Failure' },
]

const RESOURCE_OPTIONS = [
  { value: 'all', label: 'All resources' },
  { value: 'account', label: 'Account' },
  { value: 'application', label: 'Application' },
  { value: 'app_key', label: 'App key' },
  { value: 'profile', label: 'Profile' },
  { value: 'webhook', label: 'Webhook' },
  { value: 'settings', label: 'Settings' },
  { value: 'admin', label: 'Admin auth' },
]

function readAuditSearch() {
  if (typeof window === 'undefined') {
    return { action: '', actor: '', status: 'all', resourceType: 'all' }
  }
  const p = new URLSearchParams(window.location.search)
  return {
    action: p.get('action') || '',
    actor: p.get('actor') || '',
    status: p.get('status') || 'all',
    resourceType: p.get('resource_type') || 'all',
  }
}

function writeAuditSearch(next: {
  action: string
  actor: string
  status: string
  resourceType: string
}) {
  if (typeof window === 'undefined') return
  const p = new URLSearchParams(window.location.search)
  p.set('tab', 'audit')
  if (next.action) p.set('action', next.action)
  else p.delete('action')
  if (next.actor) p.set('actor', next.actor)
  else p.delete('actor')
  if (next.status !== 'all') p.set('status', next.status)
  else p.delete('status')
  if (next.resourceType !== 'all') p.set('resource_type', next.resourceType)
  else p.delete('resource_type')
  const qs = p.toString()
  window.history.replaceState(null, '', `${window.location.pathname}?${qs}${window.location.hash}`)
}

function escapeCsvCell(val: string): string {
  if (val.includes(',') || val.includes('"') || val.includes('\n')) {
    return `"${val.replaceAll('"', '""')}"`
  }
  return val
}

export function AuditPanel() {
  const api = useApi()
  const initial = useMemo(() => readAuditSearch(), [])
  const [actionFilter, setActionFilter] = useState(initial.action)
  const [actorFilter, setActorFilter] = useState(initial.actor)
  const [statusFilter, setStatusFilter] = useState(initial.status)
  const [resourceFilter, setResourceFilter] = useState(initial.resourceType)
  const [selected, setSelected] = useState<AuditEntry | null>(null)

  useEffect(() => {
    writeAuditSearch({
      action: actionFilter.trim(),
      actor: actorFilter.trim(),
      status: statusFilter,
      resourceType: resourceFilter,
    })
  }, [actionFilter, actorFilter, statusFilter, resourceFilter])

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })
  const appNames = useMemo(
    () => new Map((appsQuery.data ?? []).map((a) => [a.id, a.name])),
    [appsQuery.data],
  )

  const buildQuery = useCallback(
    (cursor?: string) => {
      const qs = new URLSearchParams({ limit: '50' })
      if (actionFilter.trim()) qs.set('action', actionFilter.trim())
      if (actorFilter.trim()) qs.set('actor', actorFilter.trim())
      if (statusFilter !== 'all') qs.set('status', statusFilter)
      if (resourceFilter !== 'all') qs.set('resource_type', resourceFilter)
      if (cursor) qs.set('cursor', cursor)
      return `?${qs.toString()}`
    },
    [actionFilter, actorFilter, statusFilter, resourceFilter],
  )

  const auditQuery = useInfiniteQuery({
    queryKey: ['admin-audit', actionFilter.trim(), actorFilter.trim(), statusFilter, resourceFilter],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => api.audit(buildQuery(pageParam), signal),
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
  })

  const items = useMemo(
    () => (auditQuery.data?.pages ?? []).flatMap((p) => p.items),
    [auditQuery.data],
  )

  function handleExportCsv() {
    const header = ['id', 'at', 'actor', 'action', 'resource_type', 'resource_id', 'app_id', 'status', 'request_id', 'summary']
    const rows = items.map((entry) =>
      [
        String(entry.id),
        entry.at,
        entry.actor,
        entry.action,
        entry.resource_type,
        entry.resource_id,
        entry.app_id,
        entry.status,
        entry.request_id,
        entry.summary,
      ]
        .map(escapeCsvCell)
        .join(','),
    )
    const csv = [header.join(','), ...rows].join('\n')
    const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `admin-audit-${new Date().toISOString().slice(0, 10)}.csv`
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  return (
    <div className="g-stack">
      <Card
        title="Admin audit log"
        description="Append-only record of operator mutations and failed admin authentication attempts."
        action={
          <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
            <Button
              size="sm"
              variant="ghost"
              icon={<Download size={13} />}
              disabled={items.length === 0}
              onClick={handleExportCsv}
            >
              Export CSV
            </Button>
            <Button
              size="sm"
              variant="secondary"
              icon={<RefreshCw size={13} className={auditQuery.isFetching ? 'g-spin' : undefined} />}
              onClick={() => void auditQuery.refetch()}
            >
              Refresh
            </Button>
          </div>
        }
      >
        <div className="g-stack">
          <div className="g-activity-filters">
            <TextInput
              aria-label="Filter by action"
              placeholder="Action (e.g. profile.update)"
              value={actionFilter}
              onChange={(e) => setActionFilter(e.target.value)}
              style={{ maxWidth: 230 }}
            />
            <TextInput
              aria-label="Filter by actor"
              placeholder="Actor (e.g. admin)"
              value={actorFilter}
              onChange={(e) => setActorFilter(e.target.value)}
              style={{ maxWidth: 180 }}
            />
            <Select
              label="Resource filter"
              className="g-filter-chip"
              value={resourceFilter}
              onChange={setResourceFilter}
              options={RESOURCE_OPTIONS}
            />
            <Select
              label="Outcome filter"
              className="g-filter-chip"
              value={statusFilter}
              onChange={setStatusFilter}
              options={STATUS_OPTIONS}
            />
          </div>

          {auditQuery.error ? (
            <ErrorCard
              title="Could not load audit log"
              error={auditQuery.error}
              onRetry={() => void auditQuery.refetch()}
            />
          ) : auditQuery.isLoading ? (
            <SkeletonList rows={6} rowHeight={40} />
          ) : items.length === 0 ? (
            <EmptyState
              icon={<History size={20} />}
              title="No admin changes in this range."
              description="Operator mutations and failed admin authentication attempts appear here."
            />
          ) : (
            <>
              <div className="g-table-wrap">
                <table className="g-table" aria-label="Admin audit entries">
                  <thead>
                    <tr>
                      <th>Time</th>
                      <th>Actor</th>
                      <th>Action</th>
                      <th>Resource</th>
                      <th>App</th>
                      <th>Status</th>
                      <th>Request</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((entry) => {
                      const appLabel = entry.app_id
                        ? appNames.get(entry.app_id) || entry.app_id
                        : '—'
                      return (
                        <tr
                          key={entry.id}
                          onClick={() => setSelected(entry)}
                          style={{ cursor: 'pointer' }}
                        >
                          <td title={formatDateTime(entry.at)}>
                            {formatRelativeTime(entry.at, entry.at)}
                          </td>
                          <td>
                            <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)' }}>
                              <Badge size="sm" variant="neutral">
                                {entry.actor}
                              </Badge>
                              {entry.auth_method && (
                                <span className="g-muted" style={{ fontSize: 11 }}>
                                  {entry.auth_method}
                                </span>
                              )}
                            </div>
                          </td>
                          <td>
                            <button
                              type="button"
                              className="g-inline-link"
                              style={{
                                border: 0,
                                background: 'transparent',
                                padding: 0,
                                font: 'inherit',
                                textAlign: 'left',
                                cursor: 'pointer',
                              }}
                              onClick={(e) => {
                                e.stopPropagation()
                                setSelected(entry)
                              }}
                            >
                              {humanizeAction(entry.action)}
                            </button>
                          </td>
                          <td className="g-mono">
                            {entry.resource_type}
                            {entry.resource_id ? ` · ${entry.resource_id.slice(0, 12)}` : ''}
                          </td>
                          <td>{appLabel}</td>
                          <td>
                            <StatusPill
                              status={entry.status === 'success' ? 'up' : 'danger'}
                              label={entry.status}
                            />
                          </td>
                          <td className="g-mono">
                            {entry.request_id ? entry.request_id.slice(0, 10) : '—'}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>

              {auditQuery.hasNextPage && (
                <div style={{ display: 'flex', justifyContent: 'center', marginTop: 'var(--space-2)' }}>
                  <Button
                    variant="secondary"
                    size="sm"
                    loading={auditQuery.isFetchingNextPage}
                    onClick={() => void auditQuery.fetchNextPage()}
                  >
                    Load more
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </Card>

      <AuditDetailSheet
        entry={selected}
        onClose={() => setSelected(null)}
        humanizeAction={humanizeAction}
      />
    </div>
  )
}
