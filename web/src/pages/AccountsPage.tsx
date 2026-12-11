import { useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useQueries, useQuery } from '@tanstack/react-query'
import { Plus, ShieldCheck } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import type { Account, AccountModels, AdminTask } from '../api'
import {
  Badge,
  Button,
  Card,
  EmptyState,
  ErrorCard,
  FlowGuide,
  PageHeader,
  ProviderMark,
  SearchInput,
  Skeleton,
  StatusPill,
} from '../components'
import { engineLabel } from '../lib/engines'
import { ConnectAccountSheet } from './accounts/ConnectAccountSheet'
import {
  authMethodLabel,
  countBusySlots,
  extractArray,
  formatDateTime,
  formatRelativeTime,
  isAccountConnected,
  useApi,
} from './system/shared'
import './home-accounts-system.css'

type AccountFilter = 'all' | 'connected' | 'attention'

export function AccountsPage() {
  const { canManageAccounts } = useAuth()
  const api = useApi()
  const [filter, setFilter] = useState<AccountFilter>('all')
  const [search, setSearch] = useState('')
  const [connectOpen, setConnectOpen] = useState(false)

  const accounts = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
    refetchInterval: 10_000,
  })

  const runningTasks = useQuery({
    queryKey: ['admin-tasks', 'running'],
    queryFn: ({ signal }) => api.tasks('?status=running&limit=100', signal),
    refetchInterval: 10_000,
    retry: false,
  })

  const accountList: Account[] = accounts.data ?? []

  const modelQueries = useQueries({
    queries: accountList.map((a) => ({
      queryKey: ['account-models', a.id],
      queryFn: ({ signal }) => api.accountModels(a.id, signal),
      staleTime: 30_000,
      retry: false,
    })),
  })

  const detailQueries = useQueries({
    queries: accountList.map((a) => ({
      queryKey: ['account-details', a.id],
      queryFn: ({ signal }) => api.accountDetails(a.id, signal),
      staleTime: 30_000,
      retry: false,
    })),
  })

  const taskRows = useMemo(
    () => extractArray<AdminTask>(runningTasks.data, ['data', 'tasks']),
    [runningTasks.data],
  )

  const connectedCount = useMemo(
    () => accountList.filter(isAccountConnected).length,
    [accountList],
  )
  const attentionCount = accountList.length - connectedCount

  const filteredAccounts = useMemo(() => {
    const q = search.trim().toLowerCase()
    return accountList.filter((account) => {
      const connected = isAccountConnected(account)
      if (filter === 'connected' && !connected) return false
      if (filter === 'attention' && connected) return false
      if (!q) return true
      const haystack = `${account.name} ${account.engine} ${engineLabel(account.engine)} ${account.group_name ?? ''}`.toLowerCase()
      return haystack.includes(q)
    })
  }, [accountList, filter, search])

  const chips: { id: AccountFilter; label: string; count: number }[] = [
    { id: 'all', label: 'All', count: accountList.length },
    { id: 'connected', label: 'Connected', count: connectedCount },
    { id: 'attention', label: 'Needs attention', count: attentionCount },
  ]

  return (
    <>
      <PageHeader
        title="Accounts"
        description="Your AI subscriptions and API keys (Codex, Claude Code, Gemini, Ollama) that execute work. Apps never see these credentials directly—grant access per app in Apps."
        action={
          <Button
            variant="primary"
            icon={<Plus size={15} />}
            disabled={!canManageAccounts}
            onClick={() => setConnectOpen(true)}
          >
            Connect account
          </Button>
        }
      />

      <FlowGuide active="accounts" counts={{ accounts: accountList.length }} />

      {accounts.error && (
        <ErrorCard
          error={accounts.error}
          onRetry={() => void accounts.refetch()}
        />
      )}

      {!accounts.isLoading && accountList.length > 0 && (
        <div className="g-filter-bar">
          <div className="g-filter-chips" role="group" aria-label="Filter accounts by status">
            {chips.map((chip) => {
              const active = filter === chip.id
              return (
                <button
                  key={chip.id}
                  type="button"
                  aria-pressed={active}
                  className={`g-chip${active ? ' is-active' : ''}`}
                  onClick={() => setFilter(chip.id)}
                >
                  <span>{chip.label}</span>
                  <span className="g-chip-count">{chip.count}</span>
                </button>
              )
            })}
          </div>

          <div className="g-search-box">
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder="Search accounts…"
              aria-label="Search accounts"
            />
          </div>
        </div>
      )}

      {accounts.isLoading ? (
        <div className="g-card-grid">
          {Array.from({ length: 6 }, (_, i) => (
            <Card key={i}>
              <div className="g-stack-sm">
                <div className="g-row-between">
                  <Skeleton width={140} height={20} />
                  <Skeleton width={82} height={24} radius={999} />
                </div>
                <Skeleton width={110} height={14} />
                <Skeleton width="100%" height={34} />
              </div>
            </Card>
          ))}
        </div>
      ) : filteredAccounts.length > 0 ? (
        <div className="g-card-grid">
          {filteredAccounts.map((account) => {
            const index = accountList.findIndex((item) => item.id === account.id)
            const modelQ = modelQueries[index]
            const detailQ = detailQueries[index]

            const catalog = modelQ?.data as AccountModels | undefined
            const visibleModels = catalog?.models
              ? catalog.models.filter((m) => m.visible !== false)
              : []
            const details = detailQ?.data as Record<string, unknown> | undefined
            const lastCheck =
              typeof details?.last_health_check === 'string'
                ? details.last_health_check
                : null
            const allowedApps = Array.isArray(details?.applications) ? details.applications : []
            const coolingDown =
              Boolean(account.cooldown_until) &&
              new Date(account.cooldown_until as string).getTime() > Date.now()

            const busySlots = countBusySlots(taskRows, account)

            return (
              <Link
                key={account.id}
                to="/accounts/$accountId"
                params={{ accountId: account.id }}
                className="g-account-card-link"
                aria-label={`${account.name}, ${engineLabel(account.engine)}`}
              >
                <Card variant="interactive" className="g-account-card">
                  <div className="g-account-card-top">
                    <div className="g-account-card-id">
                      <ProviderMark engine={account.engine} size="md" showTitle={false} />
                      <div style={{ minWidth: 0 }}>
                        <h2 className="g-account-card-name">{account.name}</h2>
                        <div className="g-account-card-engine">
                          {engineLabel(account.engine)} · {authMethodLabel(account.auth_method)}
                        </div>
                      </div>
                    </div>
                    <StatusPill
                      status={account.health}
                      enabled={account.enabled}
                      detail={account.health_detail}
                    />
                  </div>

                  {(account.group_name || coolingDown || account.health_detail) && (
                    <div className="g-row-wrap">
                      {account.group_name && <Badge size="sm">{account.group_name}</Badge>}
                      {coolingDown && (
                        <Badge size="sm" variant="warn" title={formatDateTime(account.cooldown_until!)}>
                          Cooldown · ends {formatRelativeTime(account.cooldown_until!)}
                        </Badge>
                      )}
                      {account.health_detail && !isAccountConnected(account) && (
                        <span className="g-hint-sm" title={account.health_detail}>
                          {account.health_detail}
                        </span>
                      )}
                    </div>
                  )}

                  <div className="g-account-card-stats">
                    <div className="g-account-stat">
                      <span className="g-account-stat-label">Slots</span>
                      <span className="g-account-stat-val">
                        using {busySlots} of {account.max_concurrency}
                      </span>
                    </div>

                    <div className="g-account-stat">
                      <span className="g-account-stat-label">Models</span>
                      <span className="g-account-stat-val">
                        {modelQ?.isLoading ? (
                          <Skeleton width={48} height={14} />
                        ) : modelQ?.data ? (
                          `${visibleModels.length} ${visibleModels.length === 1 ? 'model' : 'models'}`
                        ) : (
                          '—'
                        )}
                      </span>
                    </div>

                    <div className="g-account-stat">
                      <span className="g-account-stat-label">Allowed apps</span>
                      <span className="g-account-stat-val">
                        {detailQ?.isLoading ? (
                          <Skeleton width={48} height={14} />
                        ) : detailQ?.data ? (
                          allowedApps.length > 0
                            ? `${allowedApps.length} ${allowedApps.length === 1 ? 'app' : 'apps'}`
                            : 'None yet'
                        ) : (
                          '—'
                        )}
                      </span>
                    </div>

                    {(detailQ?.isLoading || Boolean(lastCheck)) && (
                      <div className="g-account-stat">
                        <span className="g-account-stat-label">Last check</span>
                        <span
                          className="g-account-stat-val"
                          title={lastCheck ? formatDateTime(lastCheck) : undefined}
                        >
                          {detailQ?.isLoading ? (
                            <Skeleton width={56} height={14} />
                          ) : (
                            formatRelativeTime(lastCheck, '')
                          )}
                        </span>
                      </div>
                    )}
                  </div>
                </Card>
              </Link>
            )
          })}
        </div>
      ) : (
        <Card>
          <EmptyState
            icon={<ShieldCheck size={20} />}
            title={accountList.length ? 'No matching accounts' : 'No accounts connected'}
            description={
              accountList.length
                ? 'No accounts match the selected filter or search query.'
                : 'Connect a Codex, Claude Code, Antigravity, or API key account so the gateway can route requests.'
            }
            action={
              accountList.length ? (
                <Button
                  variant="secondary"
                  onClick={() => {
                    setFilter('all')
                    setSearch('')
                  }}
                >
                  Show all accounts
                </Button>
              ) : (
                <Button
                  variant="primary"
                  icon={<Plus size={15} />}
                  onClick={() => setConnectOpen(true)}
                >
                  Connect account
                </Button>
              )
            }
          />
        </Card>
      )}

      <ConnectAccountSheet open={connectOpen} onOpenChange={setConnectOpen} />
    </>
  )
}
