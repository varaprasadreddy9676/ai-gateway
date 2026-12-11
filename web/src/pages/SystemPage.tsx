import { useMemo, useState } from 'react'
import { useNavigate, useSearch } from '@tanstack/react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Cpu,
  Database,
  Laptop,
  LogOut,
  Moon,
  RefreshCw,
  Server,
  Sun,
} from 'lucide-react'
import { toast } from 'sonner'
import { ApiError, type AdminTask } from '../api'
import {
  Badge,
  Button,
  Card,
  CodeBlock,
  ConfirmDialog,
  CopyText,
  EmptyState,
  ErrorCard,
  PageHeader,
  ProviderMark,
  SegmentedControl,
  Skeleton,
  SkeletonList,
  StatusPill,
  Tabs,
  type TabItem,
} from '../components'
import { clearAdminToken, getAdminToken } from '../lib/auth'
import { engineLabel, formatEngineVersion } from '../lib/engines'
import { useTheme, type ThemeMode } from '../lib/useTheme'
import { ConnectAccountSheet } from './accounts/ConnectAccountSheet'
import { AuditPanel } from './system/AuditPanel'
import { LogsPanel } from './system/LogsPanel'
import { ObservabilityPanel } from './system/ObservabilityPanel'
import { SetupChecklist } from './system/SetupChecklist'
import { SessionsPanel } from './system/SessionsPanel'
import {
  authMethodLabel,
  extractArray,
  formatDateTime,
  formatRelativeTime,
  formatUptime,
  isAccountConnected,
  serviceLabel,
  useApi,
} from './system/shared'
import './home-accounts-system.css'

export type SystemTab = 'services' | 'sessions' | 'logs' | 'observability' | 'audit' | 'settings' | 'setup'

const SYSTEM_TABS: TabItem<SystemTab>[] = [
  { value: 'services', label: 'Services' },
  { value: 'sessions', label: 'Sessions' },
  { value: 'logs', label: 'Logs' },
  { value: 'observability', label: 'Observability' },
  { value: 'audit', label: 'Audit' },
  { value: 'settings', label: 'Settings' },
  { value: 'setup', label: 'Setup guide' },
]

function maskToken(token: string): string {
  if (!token) return 'Not set'
  if (token.length <= 4) return '••••••••'
  return `••••••••${token.slice(-4)}`
}

function serviceIcon(name: string) {
  switch (name.toLowerCase()) {
    case 'worker':
      return <Cpu size={16} aria-hidden="true" />
    case 'postgres':
    case 'database':
      return <Database size={16} aria-hidden="true" />
    default:
      return <Server size={16} aria-hidden="true" />
  }
}

export function SystemPage() {
  const search = useSearch({ from: '/system' })
  const navigate = useNavigate()
  const api = useApi()
  const queryClient = useQueryClient()
  const { theme, setTheme } = useTheme()

  const tab: SystemTab = search.tab ?? 'services'
  const [connectOpen, setConnectOpen] = useState(false)

  const systemQuery = useQuery({
    queryKey: ['system'],
    queryFn: ({ signal }) => api.system(signal),
    retry: false,
  })

  // Setup guide queries (loaded when setup tab is active)
  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
    enabled: tab === 'setup',
  })

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
    enabled: tab === 'setup',
  })

  const profilesQuery = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
    enabled: tab === 'setup',
  })

  const requestsQuery = useQuery({
    queryKey: ['requests', 'setup'],
    queryFn: ({ signal }) => api.requests('?limit=1', signal),
    enabled: tab === 'setup',
    retry: false,
  })

  const tasksQuery = useQuery({
    queryKey: ['admin-tasks', 'setup'],
    queryFn: ({ signal }) => api.tasks('?limit=1', signal),
    enabled: tab === 'setup',
    retry: false,
  })

  const checkAgainMutation = useMutation({
    mutationFn: async () => {
      try {
        await api.request<{ status: string }>('/admin/v1/system/engines/refresh', {
          method: 'POST',
        })
        return 'queued' as const
      } catch (err) {
        if (err instanceof ApiError && (err.status === 404 || err.status === 503)) {
          return 'refetched' as const
        }
        throw err
      }
    },
    onSuccess: async (mode) => {
      await queryClient.invalidateQueries({ queryKey: ['system'] })
      await systemQuery.refetch()
      if (mode === 'queued') {
        toast.success('System & engine check queued')
        window.setTimeout(() => {
          void queryClient.invalidateQueries({ queryKey: ['system'] })
        }, 1500)
      } else {
        toast.success('System status refreshed')
      }
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Could not refresh system status.')
    },
  })

  const gatewayUrl = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8080'
  const adminToken = getAdminToken()

  const services = useMemo(() => {
    const list = systemQuery.data?.services ?? []
    const hasWorker = list.some((s) => s.name.toLowerCase() === 'worker')
    if (hasWorker || !systemQuery.data?.worker) return list
    return [
      ...list,
      {
        name: 'worker',
        status: systemQuery.data.worker.online ? ('up' as const) : ('down' as const),
        last_check: systemQuery.data.worker.last_heartbeat,
        managed: true,
        actions: [],
      },
    ]
  }, [systemQuery.data])

  const gatewayVersion =
    systemQuery.data?.services.find((s) => s.name.toLowerCase() === 'gateway')?.version ||
    systemQuery.data?.services.find((s) => s.version)?.version ||
    'Not reported'

  const accountList = accountsQuery.data ?? []
  const appList = appsQuery.data ?? []
  const profileList = profilesQuery.data ?? []
  const taskRows = extractArray<AdminTask>(tasksQuery.data, ['data', 'tasks'])

  const hasConnectedAccount = accountList.some(isAccountConnected)
  const hasApp = appList.length > 0
  const hasProfile = profileList.length > 0
  const hasRequest = (requestsQuery.data?.data.length ?? 0) > 0 || taskRows.length > 0

  const sampleProfile = profileList[0]?.name ?? 'chat-fast'

  const curlChatSnippet = `curl ${gatewayUrl}/v1/chat/completions \\
  -H "Authorization: Bearer <APPLICATION_KEY>" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${sampleProfile}",
    "messages": [
      { "role": "user", "content": "Hello from ai-gateway!" }
    ]
  }'`

  const curlTaskSnippet = `curl ${gatewayUrl}/v1/tasks \\
  -H "Authorization: Bearer <APPLICATION_KEY>" \\
  -H "Content-Type: application/json" \\
  -d '{
    "profile": "${sampleProfile}",
    "input": {
      "instructions": "Summarize the repository structure."
    }
  }'`

  function handleSignOut() {
    clearAdminToken()
    queryClient.clear()
    toast.success('Signed out')
    window.location.reload()
  }

  const is404 = systemQuery.error instanceof ApiError && systemQuery.error.status === 404

  return (
    <>
      <PageHeader
        title="System"
        description="Inspect gateway services, CLI sessions, runtime configuration, console settings, and setup."
        action={
          tab === 'services' ? (
            <Button
              variant="primary"
              icon={<RefreshCw size={15} />}
              loading={checkAgainMutation.isPending || systemQuery.isFetching}
              onClick={() => checkAgainMutation.mutate()}
            >
              Check again
            </Button>
          ) : undefined
        }
      />

      <Tabs
        items={SYSTEM_TABS}
        value={tab}
        onChange={(next) => void navigate({ to: '/system', search: { tab: next } })}
        ariaLabel="System sections"
      />

      {tab === 'services' && (
        <div className="g-stack">
          {systemQuery.isLoading ? (
            <>
              <div className="g-three-col">
                {Array.from({ length: 3 }, (_, i) => (
                  <Card key={i}>
                    <Skeleton width={120} height={20} />
                    <div style={{ marginTop: 14 }}>
                      <SkeletonList rows={2} rowHeight={18} />
                    </div>
                  </Card>
                ))}
              </div>
              <Card>
                <SkeletonList rows={3} rowHeight={48} />
              </Card>
            </>
          ) : is404 ? (
            <Card>
              <EmptyState
                icon={<Server size={20} />}
                title="System status unavailable"
                description="This gateway version does not expose /admin/v1/system, so service and engine status cannot be checked."
                action={
                  <Button
                    variant="secondary"
                    icon={<RefreshCw size={14} />}
                    onClick={() => void systemQuery.refetch()}
                  >
                    Check again
                  </Button>
                }
              />
            </Card>
          ) : systemQuery.error ? (
            <ErrorCard
              title="Could not load system status"
              error={systemQuery.error}
              onRetry={() => void systemQuery.refetch()}
            />
          ) : systemQuery.data ? (
            <>
              <section className="g-stack-sm" aria-label="Services">
                <h2 className="g-card-title">Services</h2>
                {services.length > 0 ? (
                  <div className="g-three-col">
                    {services.map((service) => {
                      const isWorker = service.name.toLowerCase() === 'worker'
                      const heartbeat = isWorker
                        ? systemQuery.data.worker.last_heartbeat ?? service.last_check
                        : service.last_check

                      return (
                        <Card key={service.name} className="g-service-card">
                          <div className="g-service-head">
                            <div>
                              <div className="g-service-title">
                                {serviceIcon(service.name)}
                                <span>{serviceLabel(service.name)}</span>
                              </div>
                              <div className="g-hint-sm" style={{ marginTop: 2 }}>
                                {service.version ? `v${service.version.replace(/^v/i, '')}` : 'Version not reported'}
                              </div>
                            </div>
                            <StatusPill status={service.status} detail={service.detail} />
                          </div>

                          {service.detail && (
                            <p className="g-hint-sm" style={{ margin: 0 }}>
                              {service.detail}
                            </p>
                          )}

                          <div className="g-service-meta">
                            <div className="g-detail-item">
                              <span className="g-detail-label">Uptime</span>
                              <span className="g-detail-value">
                                {formatUptime(service.uptime_s)}
                              </span>
                            </div>
                            <div className="g-detail-item">
                              <span className="g-detail-label">Last heartbeat</span>
                              <span
                                className="g-detail-value"
                                title={heartbeat ? formatDateTime(heartbeat) : undefined}
                              >
                                {formatRelativeTime(heartbeat, 'Not reported')}
                              </span>
                            </div>
                          </div>
                        </Card>
                      )
                    })}
                  </div>
                ) : (
                  <Card>
                    <EmptyState
                      icon={<Server size={20} />}
                      title="No services reported"
                      description="The gateway returned an empty service list."
                      action={
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => checkAgainMutation.mutate()}
                        >
                          Check again
                        </Button>
                      }
                    />
                  </Card>
                )}
              </section>

              <section className="g-stack-sm" aria-label="Worker instances">
                <div className="g-row-between" style={{ flexWrap: 'wrap', gap: 'var(--space-2)' }}>
                  <h2 className="g-card-title">Workers</h2>
                  {(() => {
                    const workersList = systemQuery.data.workers ?? []
                    const queueInfo = systemQuery.data.queue
                    const onlineCount = workersList.filter((w) => w.status === 'online').length
                    const staleCount = workersList.filter((w) => w.status === 'stale').length
                    const offlineCount = workersList.filter((w) => w.status === 'offline').length
                    const leaderRow = workersList.find((w) => w.leader)
                    return (
                      <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                        {workersList.length > 0 && (
                          <Badge size="sm" variant="neutral">
                            {onlineCount} online · {staleCount} stale · {offlineCount} offline
                          </Badge>
                        )}
                        {leaderRow && (
                          <Badge size="sm" variant="accent">
                            Leader: {leaderRow.worker_id}
                          </Badge>
                        )}
                        {queueInfo && (
                          <Badge size="sm" variant={queueInfo.depth > 0 ? 'warn' : 'neutral'}>
                            Queue: {queueInfo.depth}
                            {queueInfo.depth > 0 ? ` (oldest ${queueInfo.oldest_seconds}s)` : ''}
                          </Badge>
                        )}
                      </div>
                    )
                  })()}
                </div>

                {(systemQuery.data.workers ?? []).length > 0 ? (
                  <Card>
                    <div className="g-table-wrap">
                      <table className="g-table">
                        <thead>
                          <tr>
                            <th>Worker ID</th>
                            <th>Role</th>
                            <th>Version</th>
                            <th>Started</th>
                            <th>Last heartbeat</th>
                            <th>Running</th>
                            <th>Status</th>
                          </tr>
                        </thead>
                        <tbody>
                          {(systemQuery.data.workers ?? []).map((w) => (
                            <tr key={w.worker_id}>
                              <td>
                                <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                                  <code className="g-mono">{w.worker_id}</code>
                                  {w.leader && (
                                    <Badge size="sm" variant="accent">
                                      leader
                                    </Badge>
                                  )}
                                </div>
                              </td>
                              <td>
                                <Badge size="sm" variant="neutral">
                                  {w.role}
                                </Badge>
                              </td>
                              <td className="g-mono">
                                {w.version ? `v${w.version.replace(/^v/i, '')}` : '—'}
                              </td>
                              <td title={formatDateTime(w.started_at)}>
                                {formatRelativeTime(w.started_at, '—')}
                              </td>
                              <td title={formatDateTime(w.last_seen)}>
                                {formatRelativeTime(w.last_seen, '—')} ({w.age_seconds}s)
                              </td>
                              <td className="g-mono">{w.running_tasks}</td>
                              <td>
                                <StatusPill
                                  status={w.status === 'online' ? 'up' : w.status === 'stale' ? 'warn' : 'down'}
                                  label={w.status}
                                />
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </Card>
                ) : (
                  <Card>
                    <EmptyState
                      icon={<Server size={20} />}
                      title="No worker instances recorded"
                      description="Worker instance heartbeats will appear once gw worker processes register."
                    />
                  </Card>
                )}
              </section>

              <section className="g-stack-sm" aria-label="Engines">
                <h2 className="g-card-title">Engines</h2>
                {systemQuery.data.engines.length > 0 ? (
                  <div className="g-three-col">
                    {systemQuery.data.engines.map((eng) => {
                      const cleanVersion = formatEngineVersion(eng.version)
                      const versionLabel = eng.installed
                        ? cleanVersion
                          ? `Installed ${cleanVersion}`
                          : 'Installed'
                        : 'Not installed'

                      return (
                        <Card key={eng.engine} className="g-service-card">
                          <div className="g-service-head">
                            <div className="g-service-id">
                              <ProviderMark engine={eng.engine} size="md" showTitle={false} />
                              <div style={{ minWidth: 0 }}>
                                <div className="g-card-title" style={{ fontSize: 'var(--text-base)' }}>
                                  {engineLabel(eng.engine)}
                                </div>
                                {eng.capabilities.length > 0 && (
                                  <div className="g-hint-sm">
                                    {eng.capabilities.join(' · ')}
                                  </div>
                                )}
                              </div>
                            </div>
                            <StatusPill
                              status={eng.installed ? 'connected' : 'unknown'}
                              label={versionLabel}
                            />
                          </div>

                          <div className="g-stack-sm">
                            <span className="g-detail-label">Auth methods</span>
                            {eng.auth_methods.length > 0 ? (
                              <div className="g-row-wrap">
                                {eng.auth_methods.map((method) => (
                                  <Badge key={method} size="sm">
                                    {authMethodLabel(method)}
                                  </Badge>
                                ))}
                              </div>
                            ) : (
                              <span className="g-hint-sm">None reported</span>
                            )}
                          </div>
                        </Card>
                      )
                    })}
                  </div>
                ) : (
                  <Card>
                    <EmptyState
                      icon={<Cpu size={20} />}
                      title="No engines reported"
                      description="Engine inventory will appear once the worker reports installed CLIs."
                      action={
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => checkAgainMutation.mutate()}
                        >
                          Check again
                        </Button>
                      }
                    />
                  </Card>
                )}
              </section>
            </>
          ) : null}
        </div>
      )}

      {tab === 'sessions' && <SessionsPanel />}

      {tab === 'logs' && <LogsPanel />}

      {tab === 'observability' && <ObservabilityPanel />}

      {tab === 'audit' && <AuditPanel />}

      {tab === 'settings' && (
        <div className="g-stack">
          <Card
            title="Runtime configuration"
            description="Effective values read from the gateway environment. Change them in the deployment and restart; they cannot be edited from the console."
          >
            <RuntimeConfig config={systemQuery.data?.config} />
          </Card>

          <Card title="Appearance" description="Customize how the Gateway Console looks in this browser.">
            <div className="g-setting-row">
              <div className="g-setting-label">
                <strong>Theme</strong>
                <span>Choose light, dark, or match your system appearance.</span>
              </div>
              <SegmentedControl<ThemeMode>
                ariaLabel="Theme"
                value={theme}
                onChange={setTheme}
                options={[
                  {
                    value: 'system',
                    label: 'System',
                    icon: <Laptop size={13} aria-hidden="true" />,
                  },
                  {
                    value: 'light',
                    label: 'Light',
                    icon: <Sun size={13} aria-hidden="true" />,
                  },
                  {
                    value: 'dark',
                    label: 'Dark',
                    icon: <Moon size={13} aria-hidden="true" />,
                  },
                ]}
              />
            </div>
          </Card>

          <Card title="Gateway & session" description="Connection details and your current admin session.">
            <div className="g-setting-row">
              <div className="g-setting-label">
                <strong>Gateway URL</strong>
                <span>Base address clients use to reach this gateway.</span>
              </div>
              <div className="g-row-wrap">
                <CopyText value={gatewayUrl} label="gateway URL" />
                <CopyText value={`${gatewayUrl}/v1`} label="API base URL" />
              </div>
            </div>

            <div className="g-setting-row">
              <div className="g-setting-label">
                <strong>Version</strong>
                <span>Reported by the running gateway service.</span>
              </div>
              <span className="g-mono" style={{ fontSize: 'var(--text-sm)' }}>
                {systemQuery.isLoading ? <Skeleton width={72} height={16} /> : gatewayVersion}
              </span>
            </div>

            <div className="g-setting-row">
              <div className="g-setting-label">
                <strong>Admin token</strong>
                <span>Stored in this browser only; the full value is never shown.</span>
              </div>
              <div className="g-row-wrap">
                <code className="g-copy">{maskToken(adminToken)}</code>
                <ConfirmDialog
                  title="Sign out of Gateway Console?"
                  description="This clears your saved admin token from this browser. You will need to enter your admin token again to continue managing the gateway."
                  confirmLabel="Sign out"
                  trigger={
                    <>
                      <LogOut size={14} />
                      <span>Sign out</span>
                    </>
                  }
                  triggerVariant="danger"
                  triggerSize="sm"
                  onConfirm={handleSignOut}
                />
              </div>
            </div>
          </Card>
        </div>
      )}

      {tab === 'setup' && (
        <div className="g-stack">
          {accountsQuery.isLoading || appsQuery.isLoading || profilesQuery.isLoading ? (
            <Card>
              <SkeletonList rows={4} rowHeight={52} />
            </Card>
          ) : (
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
          )}

          <Card
            title="Quick start"
            description="Copy-paste a request using your gateway URL, an application key from Apps, and a profile name."
          >
            <CodeBlock
              label="Quick start examples"
              tabs={[
                { id: 'chat', label: 'Chat (cURL)', code: curlChatSnippet },
                { id: 'task', label: 'Agent task (cURL)', code: curlTaskSnippet },
              ]}
            />
          </Card>

          <ConnectAccountSheet open={connectOpen} onOpenChange={setConnectOpen} />
        </div>
      )}
    </>
  )
}

function RuntimeConfig({ config }: { config?: Record<string, unknown> }) {
  if (!config) {
    return <span className="g-hint-sm">This gateway version does not report runtime configuration.</span>
  }
  const rows: { label: string; value: string; hint?: string }[] = [
    { label: 'Version', value: configValue(config.version), hint: 'GW_VERSION' },
    { label: 'Listen address', value: configValue(config.listen), hint: 'GW_LISTEN' },
    { label: 'Model gateway', value: config.bifrost_configured ? 'Configured' : 'Not configured', hint: 'GW_BIFROST_URL' },
    { label: 'Task workers', value: configValue(config.task_workers), hint: 'GW_TASK_WORKERS' },
    { label: 'Default app in-flight cap', value: String(config.app_max_inflight ?? 0), hint: 'GW_APP_MAX_INFLIGHT (0 = unlimited)' },
    { label: 'Read-only workspace root', value: configValue(config.workspace_root), hint: 'GW_WORKSPACE_ROOT' },
    { label: 'Writable workspace root', value: configValue(config.workspace_rw_root), hint: 'GW_WORKSPACE_RW_ROOT' },
    { label: 'Workspace copy limit', value: formatBytes(config.workspace_copy_max_bytes), hint: 'GW_WORKSPACE_COPY_MAX_BYTES' },
    { label: 'Runner image', value: configValue(config.runner_image), hint: 'GW_RUNNER_IMAGE' },
    { label: 'Agent network', value: configValue(config.agent_network), hint: 'GW_AGENT_NETWORK' },
    { label: 'Shutdown drain', value: configValue(config.shutdown_timeout), hint: 'GW_SHUTDOWN_TIMEOUT' },
    { label: 'Readiness needs worker', value: configValue(config.ready_require_worker), hint: 'GW_READY_REQUIRE_WORKER' },
    { label: 'Session retention', value: configValue(config.session_retention), hint: 'GW_SESSION_RETENTION' },
    { label: 'Task retention', value: configValue(config.task_retention), hint: 'GW_TASK_RETENTION' },
    { label: 'Request retention', value: configValue(config.request_retention), hint: 'GW_REQUEST_RETENTION' },
    { label: 'File retention', value: configValue(config.file_retention), hint: 'GW_FILE_RETENTION' },
    { label: 'Log format', value: configValue(config.log_format), hint: 'GW_LOG_FORMAT' },
    { label: 'Log level', value: configValue(config.log_level), hint: 'GW_LOG_LEVEL' },
    { label: 'Log stream level', value: configValue(config.log_stream_level), hint: 'GW_LOG_STREAM_LEVEL' },
    { label: 'Log retention', value: configValue(config.log_retention), hint: 'GW_LOG_RETENTION' },
    { label: 'Custom CLI directory', value: configValue(config.cli_dir), hint: 'GW_CLI_DIR' },
    { label: 'Capture request bodies', value: configValue(config.trace_bodies), hint: 'GW_TRACE_BODIES' },
    { label: 'Private webhook targets', value: configValue(config.webhook_allow_private), hint: 'GW_WEBHOOK_ALLOW_PRIVATE' },
  ]
  return (
    <div>
      {rows.map((row) => (
        <div key={row.label} className="g-setting-row">
          <div className="g-setting-label">
            <strong>{row.label}</strong>
            <span>{row.hint}</span>
          </div>
          <span className="g-mono">{row.value}</span>
        </div>
      ))}
    </div>
  )
}

function configValue(value: unknown): string {
  if (typeof value === 'boolean') return value ? 'Enabled' : 'Disabled'
  if (typeof value === 'number') return String(value)
  if (typeof value === 'string') return value.trim() ? value : 'Not configured'
  return 'Not configured'
}

function formatBytes(value: unknown): string {
  const bytes = Number(value)
  if (!Number.isFinite(bytes) || bytes <= 0) return 'Not configured'
  const gib = bytes / 1073741824
  return `${gib >= 1 ? gib.toFixed(1) : (bytes / 1048576).toFixed(0)} ${gib >= 1 ? 'GiB' : 'MiB'}`
}
