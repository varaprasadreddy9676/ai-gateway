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
import { SetupChecklist } from './system/SetupChecklist'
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

export type SystemTab = 'services' | 'settings' | 'setup'

const SYSTEM_TABS: TabItem<SystemTab>[] = [
  { value: 'services', label: 'Services' },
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
        description="Inspect gateway services, installed engines, console settings, and setup."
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

      {tab === 'settings' && (
        <div className="g-stack">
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
