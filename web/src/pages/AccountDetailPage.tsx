import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from '@tanstack/react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity as ActivityIcon,
  AppWindow,
  CheckCircle2,
  Cpu,
  Edit3,
  LogOut,
  RefreshCw,
  Route,
  RotateCw,
  Trash2,
  Zap,
} from 'lucide-react'
import { toast } from 'sonner'
import type { Account, AdminTask, Application } from '../api'
import {
  Badge,
  Button,
  Card,
  ConfirmDialog,
  CopyText,
  EmptyState,
  ErrorCard,
  HealthScore,
  PageHeader,
  ProviderMark,
  SkeletonList,
  StatusPill,
  ThinkingOrb,
  type HealthAccount,
} from '../components'
import { capabilityBadges } from '../lib/capabilities'
import { engineLabel, formatEngineVersion } from '../lib/engines'
import { EditAccountSheet } from './accounts/EditAccountSheet'
import { ReconnectAccountSheet } from './accounts/ReconnectAccountSheet'
import {
  authMethodLabel,
  countBusySlots,
  extractArray,
  formatDateTime,
  formatDuration,
  formatRelativeTime,
  hasFastSpeed,
  useApi,
} from './system/shared'
import './home-accounts-system.css'

function buildAccountHealth(
  account: Account,
  busySlots: number,
  modelCount: number,
  lastHealthCheck: string | null,
  loginExpiresAt: string | null,
  hasAction: boolean,
): HealthAccount {
  const healthLower = (account.health || 'unknown').toLowerCase()
  const isUp = ['up', 'healthy', 'connected', 'ok'].includes(healthLower)
  const isDown = ['down', 'failed', 'error'].includes(healthLower)
  const connStatus = !account.enabled ? 'warn' : isUp ? 'ok' : isDown ? 'bad' : 'warn'
  const connPoints = !account.enabled ? 20 : isUp ? 40 : isDown ? 5 : 22

  const slotRatio = account.max_concurrency > 0 ? busySlots / account.max_concurrency : 1
  const slotStatus = slotRatio < 0.8 ? 'ok' : slotRatio < 1 ? 'warn' : 'bad'
  const slotPoints = slotRatio < 0.8 ? 25 : slotRatio < 1 ? 15 : 6

  const expiresSoon =
    loginExpiresAt != null && new Date(loginExpiresAt).getTime() - Date.now() < 48 * 3600 * 1000
  const authStatus = !account.enabled || isDown ? 'bad' : expiresSoon ? 'warn' : 'ok'
  const authPoints = !account.enabled || isDown ? 5 : expiresSoon ? 12 : 20

  const catalogStatus = modelCount > 0 ? 'ok' : 'warn'
  const catalogPoints = modelCount > 0 ? 15 : 8

  const suggestionText = !account.enabled
    ? 'Account is disabled and excluded from routing.'
    : isDown
      ? account.health_detail || 'Connection check failed. Test or reconnect this account.'
      : isUp
        ? 'Connection verified and ready to route traffic.'
        : 'Connection has not been verified recently.'

  return {
    factors: [
      {
        key: 'connection',
        label: 'Connection',
        status: connStatus,
        value: !account.enabled ? 'Disabled' : isUp ? 'Connected' : isDown ? 'Down' : 'Unknown',
        unit: lastHealthCheck ? formatRelativeTime(lastHealthCheck) : undefined,
        summary: `Account connection is ${account.health || 'unknown'}`,
        points: connPoints,
        max: 40,
        detail: account.health_detail
          ? [account.health_detail]
          : ['Verified via worker connection probe.'],
      },
      {
        key: 'capacity',
        label: 'Concurrency',
        status: slotStatus,
        value: `${busySlots}/${account.max_concurrency}`,
        unit: 'slots',
        summary: `Using ${busySlots} of ${account.max_concurrency} slots`,
        points: slotPoints,
        max: 25,
        detail: [`Maximum concurrent tasks configured: ${account.max_concurrency}.`],
      },
      {
        key: 'auth',
        label: 'Credentials',
        status: authStatus,
        value: account.auth_method === 'subscription' ? (expiresSoon ? 'Expiring' : 'Active') : 'API key',
        summary: `Auth method ${account.auth_method}`,
        points: authPoints,
        max: 20,
        detail: loginExpiresAt
          ? [`Sign-in expires ${formatDateTime(loginExpiresAt)}.`]
          : ['No upcoming sign-in expiry reported.'],
      },
      {
        key: 'models',
        label: 'Model catalog',
        status: catalogStatus,
        value: String(modelCount),
        unit: modelCount === 1 ? 'model' : 'models',
        summary: `${modelCount} visible models`,
        points: catalogPoints,
        max: 15,
        detail:
          modelCount > 0
            ? [`${modelCount} models available for profile targets.`]
            : ['Refresh models to populate available targets.'],
      },
    ],
    suggestion: hasAction
      ? {
          text: suggestionText,
          action: 'Run test',
          icon: 'bolt',
          done: isUp && account.enabled,
          doneLabel: 'Verified',
          doneText: suggestionText,
        }
      : undefined,
  }
}

export function AccountDetailPage() {
  const { accountId } = useParams({ from: '/accounts/$accountId' })
  const api = useApi()
  const queryClient = useQueryClient()
  const navigate = useNavigate()

  const [reconnectOpen, setReconnectOpen] = useState(false)
  const [editOpen, setEditOpen] = useState(false)
  const [inlineTest, setInlineTest] = useState<{
    state: 'running' | 'done' | 'error'
    message: string
    status?: string
  } | null>(null)
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const detailsQuery = useQuery({
    queryKey: ['account-details', accountId],
    queryFn: ({ signal }) => api.accountDetails(accountId, signal),
    retry: false,
  })

  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
  })

  const profilesQuery = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
  })

  const modelsQuery = useQuery({
    queryKey: ['account-models', accountId],
    queryFn: ({ signal }) => api.accountModels(accountId, signal),
    retry: false,
  })

  const tasksQuery = useQuery({
    queryKey: ['admin-tasks', 'account', accountId],
    queryFn: ({ signal }) =>
      api.tasks(`?account=${encodeURIComponent(accountId)}&limit=10`, signal),
    retry: false,
  })

  const detailRecord =
    detailsQuery.data && typeof detailsQuery.data === 'object'
      ? (detailsQuery.data as Record<string, unknown>)
      : {}

  const accountFromDetails =
    detailRecord.account && typeof detailRecord.account === 'object'
      ? (detailRecord.account as Account)
      : undefined
  const accountFromList = accountsQuery.data?.find((a) => a.id === accountId)
  const account = accountFromDetails ?? accountFromList

  const allowedApps = useMemo(
    () => extractArray<Application>(detailRecord.applications, ['applications']),
    [detailRecord.applications],
  )
  const appNameMap = useMemo(
    () => new Map(allowedApps.map((a) => [a.id, a.name])),
    [allowedApps],
  )

  const accountNameMap = useMemo(
    () => new Map((accountsQuery.data ?? []).map((item) => [item.id, item.name])),
    [accountsQuery.data],
  )

  const fallbackRouting = useMemo(() => {
    const entries: Array<{
      profile: string
      role: string
      fallback: string | undefined
    }> = []
    for (const profile of profilesQuery.data ?? []) {
      const targets = profile.targets ?? []
      targets.forEach((target, index) => {
        if (target.account_id !== accountId) return
        const next = targets.slice(index + 1).find((candidate) => (
          candidate.account_id && candidate.account_id !== accountId
        ))
        entries.push({
          profile: profile.name,
          role: index === 0 ? 'Primary' : `Fallback ${index}`,
          fallback: next?.account_id ? accountNameMap.get(next.account_id) : undefined,
        })
      })
    }
    return entries
  }, [accountId, accountNameMap, profilesQuery.data])

  const recentTasks = useMemo(() => {
    const fromTasks = extractArray<AdminTask>(tasksQuery.data, ['data', 'tasks'])
    if (fromTasks.length > 0) return fromTasks.slice(0, 10)
    return extractArray<AdminTask>(detailRecord.active_tasks, ['active_tasks']).slice(0, 10)
  }, [detailRecord.active_tasks, tasksQuery.data])

  const busySlots = account ? countBusySlots(recentTasks, account) : 0
  const coolingDown =
    Boolean(account?.cooldown_until) &&
    new Date(account!.cooldown_until as string).getTime() > Date.now()

  const lastHealthCheck =
    typeof detailRecord.last_health_check === 'string' ? detailRecord.last_health_check : null
  const loginExpiresAt =
    typeof detailRecord.login_expires_at === 'string'
      ? detailRecord.login_expires_at
      : account?.login_expires_at ?? null
  const engineVersionRaw =
    typeof detailRecord.engine_version === 'string' ? detailRecord.engine_version : null
  const engineVersion = formatEngineVersion(engineVersionRaw) ?? engineVersionRaw

  const testMutation = useMutation({
    mutationFn: () => api.testAccount(accountId),
    onSuccess: async () => {
      const previousCheck = lastHealthCheck
      setInlineTest({
        state: 'running',
        message: 'Connection test queued. Checking account health…',
      })
      toast.success('Connection test queued')

      for (let i = 0; i < 6; i += 1) {
        await new Promise((resolve) => window.setTimeout(resolve, 1500))
        if (!mountedRef.current) return
        try {
          const fresh = (await api.accountDetails(accountId)) as Record<string, unknown>
          const freshAccount =
            fresh.account && typeof fresh.account === 'object'
              ? (fresh.account as Account)
              : undefined
          const freshCheck =
            typeof fresh.last_health_check === 'string' ? fresh.last_health_check : null

          if (freshCheck && freshCheck !== previousCheck) {
            await Promise.all([
              queryClient.invalidateQueries({ queryKey: ['accounts'] }),
              queryClient.invalidateQueries({ queryKey: ['account-details', accountId] }),
            ])
            if (!mountedRef.current) return
            const health = freshAccount?.health ?? 'unknown'
            const detail =
              freshAccount?.health_detail ||
              (['up', 'healthy', 'connected', 'ok'].includes(health.toLowerCase())
                ? 'Connection verified and ready.'
                : `Health check finished with status: ${health}.`)
            setInlineTest({
              state: 'done',
              status: health,
              message: detail,
            })
            return
          }
        } catch {
          // Continue polling briefly
        }
      }

      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['accounts'] }),
        queryClient.invalidateQueries({ queryKey: ['account-details', accountId] }),
      ])
      if (mountedRef.current) {
        setInlineTest({
          state: 'done',
          status: account?.health ?? 'unknown',
          message: 'Health check queued on the worker. Status will update once complete.',
        })
      }
    },
    onError: (err) => {
      const msg = err instanceof Error ? err.message : 'Connection test failed.'
      setInlineTest({ state: 'error', message: msg })
      toast.error(msg)
    },
  })

  const refreshModelsMutation = useMutation({
    mutationFn: () => api.refreshAccountModels(accountId),
    onSuccess: async () => {
      toast.success('Model refresh queued')
      await queryClient.invalidateQueries({ queryKey: ['account-models', accountId] })
      window.setTimeout(() => {
        if (mountedRef.current) {
          void queryClient.invalidateQueries({ queryKey: ['account-models', accountId] })
        }
      }, 2000)
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Could not refresh models.')
    },
  })

  const clearCredentialsMutation = useMutation({
    mutationFn: () => api.deleteAccountCredentials(accountId),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['accounts'] }),
        queryClient.invalidateQueries({ queryKey: ['account-details', accountId] }),
        queryClient.invalidateQueries({ queryKey: ['system'] }),
      ])
      toast.success('Credential removal requested')
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Could not clear credentials.')
    },
  })

  const removeMutation = useMutation({
    mutationFn: () => api.deleteAccount(accountId),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['accounts'] }),
        queryClient.invalidateQueries({ queryKey: ['account-details'] }),
        queryClient.invalidateQueries({ queryKey: ['application-details'] }),
        queryClient.invalidateQueries({ queryKey: ['allowed-accounts'] }),
      ])
      toast.success('Account removed')
      void navigate({ to: '/accounts' })
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Could not remove account.')
    },
  })

  const isLoading = detailsQuery.isLoading && !account
  const visibleModels = (modelsQuery.data?.models ?? []).filter((m) => m.visible !== false)

  if (isLoading) {
    return (
      <>
        <PageHeader
          title="Account"
          breadcrumbs={[{ label: 'Accounts', to: '/accounts' }, { label: accountId }]}
        />
        <Card>
          <SkeletonList rows={4} />
        </Card>
      </>
    )
  }

  if (detailsQuery.error && !account) {
    return (
      <>
        <PageHeader
          title="Account"
          breadcrumbs={[{ label: 'Accounts', to: '/accounts' }, { label: accountId }]}
          action={
            <Link to="/accounts">
              <Button variant="secondary">Back to accounts</Button>
            </Link>
          }
        />
        <ErrorCard
          title="Could not load account"
          error={detailsQuery.error}
          onRetry={() => void detailsQuery.refetch()}
        />
      </>
    )
  }

  if (!account) {
    return (
      <>
        <PageHeader
          title="Account not found"
          breadcrumbs={[{ label: 'Accounts', to: '/accounts' }, { label: accountId }]}
        />
        <Card>
          <EmptyState
            icon={<Cpu size={20} />}
            title="Account unavailable"
            description="This account may have been removed or you do not have access."
            action={
              <Link to="/accounts">
                <Button variant="primary">Back to accounts</Button>
              </Link>
            }
          />
        </Card>
      </>
    )
  }

  return (
    <>
      <PageHeader
        title={account.name}
        description={`${engineLabel(account.engine)} · ${authMethodLabel(account.auth_method)}`}
        breadcrumbs={[
          { label: 'Accounts', to: '/accounts' },
          { label: account.name },
        ]}
        action={
          <div className="g-row-wrap">
            <StatusPill
              status={account.health}
              enabled={account.enabled}
              detail={account.health_detail}
            />
            <Button
              variant="primary"
              icon={<Zap size={15} />}
              loading={testMutation.isPending}
              onClick={() => testMutation.mutate()}
            >
              Test connection
            </Button>
            <Button
              variant="secondary"
              icon={<RotateCw size={14} />}
              onClick={() => setReconnectOpen(true)}
            >
              Reconnect
            </Button>
            <Button
              variant="secondary"
              icon={<Edit3 size={14} />}
              onClick={() => setEditOpen(true)}
            >
              Edit
            </Button>
            {account.auth_method !== 'none' && (
              <ConfirmDialog
                title={`Clear credentials for ${account.name}?`}
                description={
                  account.auth_method === 'api_key'
                    ? 'The stored API key is deleted and the account can no longer run requests until a new key is set.'
                    : 'The saved CLI sign-in is signed out and the account can no longer run requests until it signs in again.'
                }
                confirmLabel="Clear credentials"
                trigger={
                  <>
                    <LogOut size={14} />
                    <span>Clear credentials</span>
                  </>
                }
                triggerVariant="secondary"
                triggerSize="md"
                onConfirm={async () => {
                  await clearCredentialsMutation.mutateAsync()
                }}
              />
            )}
            <ConfirmDialog
              title={`Remove ${account.name}?`}
              description="Removing this account deletes its configuration and saved credentials. Any apps and routing profiles that use it will stop routing requests through this account."
              confirmLabel="Remove account"
              trigger={
                <>
                  <Trash2 size={14} />
                  <span>Remove</span>
                </>
              }
              triggerVariant="danger"
              triggerSize="md"
              onConfirm={async () => {
                await removeMutation.mutateAsync()
              }}
            />
          </div>
        }
      />

      {inlineTest && (
        <div
          className={`g-notice-box${
            inlineTest.state === 'done' &&
            inlineTest.status &&
            ['up', 'healthy', 'connected', 'ok'].includes(inlineTest.status.toLowerCase())
              ? ' is-success'
              : inlineTest.state === 'error'
                ? ' is-warn'
                : ''
          }`}
          role="status"
        >
          {inlineTest.state === 'running' ? (
            <ThinkingOrb state="connecting" size={20} aria-hidden="true" />
          ) : inlineTest.status ? (
            <StatusPill status={inlineTest.status} />
          ) : (
            <CheckCircle2 size={16} style={{ flexShrink: 0 }} aria-hidden="true" />
          )}
          <span style={{ flex: 1 }}>{inlineTest.message}</span>
          <Button variant="ghost" size="sm" onClick={() => setInlineTest(null)}>
            Dismiss
          </Button>
        </div>
      )}

      {detailsQuery.error && (
        <ErrorCard
          title="Some account details could not be loaded"
          error={detailsQuery.error}
          onRetry={() => void detailsQuery.refetch()}
        />
      )}

      <div className="g-two-col">
        <Card title="Overview">
        <div className="g-detail-grid">
          <div className="g-detail-item">
            <span className="g-detail-label">Engine</span>
            <span className="g-detail-value g-row-wrap">
              <ProviderMark engine={account.engine} size="sm" showTitle={false} />
              <span>
                {engineLabel(account.engine)}
                {engineVersion ? ` (${engineVersion})` : ''}
              </span>
            </span>
          </div>

          <div className="g-detail-item">
            <span className="g-detail-label">Auth method</span>
            <span className="g-detail-value">{authMethodLabel(account.auth_method)}</span>
          </div>

          <div className="g-detail-item">
            <span className="g-detail-label">Concurrency</span>
            <span className="g-detail-value">
              using {busySlots} of {account.max_concurrency} slots
            </span>
          </div>

          <div className="g-detail-item">
            <span className="g-detail-label">Sign-in expiry</span>
            <span
              className="g-detail-value"
              title={loginExpiresAt ? formatDateTime(loginExpiresAt) : undefined}
            >
              {loginExpiresAt
                ? `${formatDateTime(loginExpiresAt)} (${formatRelativeTime(loginExpiresAt)})`
                : account.auth_method === 'subscription'
                  ? 'Not reported'
                  : 'Does not expire'}
            </span>
          </div>

          {lastHealthCheck && (
            <div className="g-detail-item">
              <span className="g-detail-label">Last check</span>
              <span
                className="g-detail-value"
                title={formatDateTime(lastHealthCheck)}
              >
                {formatRelativeTime(lastHealthCheck)} · {formatDateTime(lastHealthCheck)}
              </span>
            </div>
          )}

          <div className="g-detail-item">
            <span className="g-detail-label">Group</span>
            <span className="g-detail-value">{account.group_name || 'None'}</span>
          </div>

          <div className="g-detail-item">
            <span className="g-detail-label">Account ID</span>
            <span className="g-detail-value">
              <CopyText
                value={account.id}
                display={account.id.slice(0, 12)}
                label="account ID"
              />
            </span>
          </div>

          {account.health_detail && (
            <div className="g-detail-item">
              <span className="g-detail-label">Health note</span>
              <span className="g-detail-value">{account.health_detail}</span>
            </div>
          )}

          {coolingDown && account.cooldown_until && (
            <div className="g-detail-item">
              <span className="g-detail-label">Cooldown</span>
              <span className="g-detail-value" title={formatDateTime(account.cooldown_until)}>
                Active · resumes {formatRelativeTime(account.cooldown_until)} ({formatDateTime(account.cooldown_until)})
              </span>
            </div>
          )}
        </div>
      </Card>

      <HealthScore
        label="Operational health"
        account={buildAccountHealth(
          account,
          busySlots,
          visibleModels.length,
          lastHealthCheck,
          loginExpiresAt,
          true,
        )}
        onAction={async () => {
          await testMutation.mutateAsync()
        }}
      />
      </div>

      <Card
        title="Fallback routing"
        description="Fallback accounts are configured per profile, not on the account itself. This shows where this account is used and what the router tries next."
        action={
          <Link to="/profiles">
            <Button variant="secondary" size="sm">
              Manage profiles
            </Button>
          </Link>
        }
      >
        {fallbackRouting.length > 0 ? (
          <div className="g-list">
            {fallbackRouting.map((entry) => (
              <div className="g-list-row" key={`${entry.profile}-${entry.role}`}>
                <div className="g-list-row-main">
                  <div className="g-list-row-text">
                    <span className="g-list-row-title">{entry.profile}</span>
                    <span className="g-list-row-sub">
                      {entry.fallback
                        ? `Fallback after this account: ${entry.fallback}`
                        : 'Last target · no fallback after this account'}
                    </span>
                  </div>
                </div>
                <div className="g-list-row-meta">
                  <Badge size="sm" variant={entry.role === 'Primary' ? 'info' : 'neutral'}>
                    {entry.role}
                  </Badge>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <EmptyState
            icon={<Route size={20} />}
            title="Not used by a profile"
            description="This account can be selected as a primary or fallback target in Profiles."
            action={
              <Link to="/profiles">
                <Button variant="secondary" size="sm">
                  Configure profiles
                </Button>
              </Link>
            }
          />
        )}
      </Card>

      <Card
        title="Models"
        description={
          modelsQuery.data?.last_refreshed_at
            ? `Last refreshed ${formatRelativeTime(modelsQuery.data.last_refreshed_at)}`
            : 'Discovered models and supported reasoning options for this account.'
        }
        action={
          <Button
            variant="secondary"
            size="sm"
            icon={<RefreshCw size={13} />}
            loading={refreshModelsMutation.isPending}
            onClick={() => refreshModelsMutation.mutate()}
          >
            Refresh models
          </Button>
        }
      >
        {modelsQuery.data?.last_error && (
          <div style={{ marginBottom: 'var(--space-4)' }}>
            <ErrorCard
              title="Last model refresh failed"
              error={modelsQuery.data.last_error}
              onRetry={() => refreshModelsMutation.mutate()}
            />
          </div>
        )}

        {modelsQuery.isLoading ? (
          <SkeletonList rows={3} rowHeight={54} />
        ) : modelsQuery.error ? (
          <ErrorCard
            title="Could not load models"
            error={modelsQuery.error}
            onRetry={() => void modelsQuery.refetch()}
          />
        ) : visibleModels.length > 0 ? (
          <div className="g-model-list">
            {visibleModels.map((m) => (
              <div className="g-model-row" key={m.model}>
                <div className="g-model-main">
                  <div className="g-model-title-row">
                    <span className="g-model-name">{m.label || m.model}</span>
                    {hasFastSpeed(m.speeds) && (
                      <Badge variant="accent" size="sm">
                        Fast
                      </Badge>
                    )}
                    {m.label && m.label !== m.model && (
                      <CopyText value={m.model} label="model ID" />
                    )}
                    {capabilityBadges(m.capabilities, m.context_window).map((badge) => (
                      <Badge key={badge} variant="neutral" size="sm">
                        {badge}
                      </Badge>
                    ))}
                  </div>
                  {m.description && <span className="g-hint-sm">{m.description}</span>}
                </div>

                {m.efforts && m.efforts.length > 0 && (
                  <div className="g-model-badges" aria-label="Supported effort levels">
                    {m.efforts.map((effort) => (
                      <Badge
                        key={effort}
                        size="sm"
                        variant={effort === m.default_effort ? 'info' : 'neutral'}
                      >
                        {effort === m.default_effort ? `${effort} · default` : effort}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
            ))}
          </div>
        ) : (
          <EmptyState
            icon={<Cpu size={20} />}
            title="No models discovered yet"
            description="Models are populated after this account passes a connection check or runs a catalog refresh. Click Refresh models to discover available models now."
            action={
              <Button
                variant="secondary"
                size="sm"
                icon={<RefreshCw size={13} />}
                loading={refreshModelsMutation.isPending}
                onClick={() => refreshModelsMutation.mutate()}
              >
                Refresh models
              </Button>
            }
          />
        )}
      </Card>

      <div className="g-two-col">
        <Card
          title="Recent activity"
          description="Last 10 tasks executed with this account."
          action={
            <Link to="/activity" search={{ tab: 'tasks' }}>
              <Button variant="ghost" size="sm">
                View all
              </Button>
            </Link>
          }
        >
          {tasksQuery.isLoading ? (
            <SkeletonList rows={3} rowHeight={46} />
          ) : tasksQuery.error && !recentTasks.length ? (
            <ErrorCard
              title="Could not load tasks"
              error={tasksQuery.error}
              onRetry={() => void tasksQuery.refetch()}
            />
          ) : recentTasks.length > 0 ? (
            <div className="g-list">
              {recentTasks.map((task) => {
                const ts = task.started_at || task.created_at || ''
                return (
                  <Link
                    key={task.id}
                    to="/activity/tasks/$taskId"
                    params={{ taskId: task.id }}
                    className="g-list-row g-list-row-clickable"
                  >
                    <div className="g-list-row-main">
                      <div className="g-list-row-text">
                        <span className="g-list-row-title">{task.profile}</span>
                        <span className="g-list-row-sub" title={formatDateTime(ts)}>
                          {(task.application_id
                            ? appNameMap.get(task.application_id)
                            : undefined) ||
                            (task.application
                              ? appNameMap.get(task.application) || task.application
                              : undefined) ||
                            'Unknown app'}{' '}
                          · {formatRelativeTime(ts, 'Just now')}
                        </span>
                      </div>
                    </div>
                    <div className="g-list-row-meta">
                      <span className="g-slot-pill">{formatDuration(task.duration_ms)}</span>
                      <StatusPill status={task.status} />
                    </div>
                  </Link>
                )
              })}
            </div>
          ) : (
            <EmptyState
              icon={<ActivityIcon size={20} />}
              title="No tasks yet"
              description="Tasks routed through this account will appear here."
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

        <Card
          title="Apps allowed to use it"
          description="Only listed apps can route requests through this account. Grant or revoke access inside an app's Access tab."
          action={
            <Link to="/apps">
              <Button variant="ghost" size="sm">
                Manage apps
              </Button>
            </Link>
          }
        >
          {allowedApps.length > 0 ? (
            <div className="g-list">
              {allowedApps.map((app) => (
                <Link
                  key={app.id}
                  to="/apps/$appId"
                  params={{ appId: app.id }}
                  search={{ tab: 'access' }}
                  className="g-list-row g-list-row-clickable"
                >
                  <div className="g-list-row-main">
                    <div className="g-list-row-text">
                      <span className="g-list-row-title">{app.name}</span>
                      <span className="g-list-row-sub">
                        {app.group_name ? `${app.group_name} · ` : ''}
                        {app.id.slice(0, 12)}
                      </span>
                    </div>
                  </div>
                  <div className="g-list-row-meta">
                    <StatusPill
                      status={app.disabled ? 'disabled' : 'connected'}
                      label={app.disabled ? 'Disabled' : 'Allowed'}
                    />
                  </div>
                </Link>
              ))}
            </div>
          ) : (
            <EmptyState
              icon={<AppWindow size={20} />}
              title="No apps allowed yet"
              description="Grant an application access to this account in Apps before it can route requests here."
              action={
                <Link to="/apps">
                  <Button variant="secondary" size="sm">
                    Manage apps
                  </Button>
                </Link>
              }
            />
          )}
        </Card>
      </div>

      <ReconnectAccountSheet
        account={account}
        open={reconnectOpen}
        onOpenChange={setReconnectOpen}
      />

      <EditAccountSheet
        account={account}
        open={editOpen}
        onOpenChange={setEditOpen}
      />
    </>
  )
}
