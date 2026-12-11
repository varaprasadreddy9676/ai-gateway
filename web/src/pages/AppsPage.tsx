import { useMemo, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useQueries, useQuery } from '@tanstack/react-query'
import { AppWindow, Plus } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { createApi } from '../api'
import {
  Badge,
  Button,
  Card,
  CopyText,
  EmptyState,
  ErrorCard,
  FlowGuide,
  PageHeader,
  ProviderMark,
  SearchInput,
  Skeleton,
  StatusPill,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { engineLabel } from '../lib/engines'
import { absoluteTime, compactNumber, relativeTime } from '../lib/format'
import { AppCreateSheet } from './apps/AppCreateSheet'
import { parseAppDetails } from './apps/types'
import './apps-profiles-playground.css'

export function AppsPage() {
  const { canManageApps } = useAuth()
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const navigate = useNavigate()

  const [search, setSearch] = useState('')
  const [createOpen, setCreateOpen] = useState(false)

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })

  const apps = appsQuery.data ?? []

  const detailsQueries = useQueries({
    queries: apps.map((app) => ({
      queryKey: ['application-details', app.id],
      queryFn: ({ signal }: { signal: AbortSignal }) => api.applicationDetails(app.id, signal),
      retry: false,
    })),
  })

  const detailsByAppId = useMemo(() => {
    const map = new Map<string, (typeof detailsQueries)[number]>()
    apps.forEach((app, idx) => {
      map.set(app.id, detailsQueries[idx])
    })
    return map
  }, [apps, detailsQueries])

  const filteredApps = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return apps
    return apps.filter(
      (app) =>
        app.name.toLowerCase().includes(q) ||
        (app.group_name ?? '').toLowerCase().includes(q) ||
        app.id.toLowerCase().includes(q),
    )
  }, [apps, search])

  return (
    <>
      <PageHeader
        title="Apps"
        description="Client software that calls this gateway (APIs, scripts, bots). Each app gets its own gwk_ key, chooses which Accounts it may use, and sets optional webhook or workspace rules."
        action={
          <Button
            variant="primary"
            icon={<Plus size={15} />}
            disabled={!canManageApps}
            onClick={() => setCreateOpen(true)}
          >
            Create app
          </Button>
        }
      />

      <FlowGuide active="apps" counts={{ apps: apps.length }} />

      {Boolean(appsQuery.error) && (
        <ErrorCard
          title="Could not load apps"
          error={appsQuery.error}
          onRetry={() => void appsQuery.refetch()}
        />
      )}

      {!appsQuery.isLoading && apps.length > 0 && (
        <div className="g-toolbar">
          <div className="g-toolbar-search">
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder="Search apps by name or group…"
              aria-label="Search apps"
            />
          </div>
          <span className="g-toolbar-meta">
            {filteredApps.length} {filteredApps.length === 1 ? 'app' : 'apps'}
          </span>
        </div>
      )}

      {appsQuery.isLoading ? (
        <div className="g-apps-grid" aria-busy="true" aria-label="Loading apps">
          {Array.from({ length: 3 }, (_, idx) => (
            <Card key={idx}>
              <div className="g-form-stack">
                <Skeleton height={22} width="55%" />
                <Skeleton height={24} width="40%" />
                <Skeleton height={44} />
              </div>
            </Card>
          ))}
        </div>
      ) : apps.length === 0 && !appsQuery.error ? (
        <Card>
          <EmptyState
            icon={<AppWindow size={20} />}
            title="No apps yet"
            description="Create an app to issue API keys and choose which provider accounts it may call."
            action={
              <Button
                variant="primary"
                icon={<Plus size={15} />}
                onClick={() => setCreateOpen(true)}
              >
                Create app
              </Button>
            }
          />
        </Card>
      ) : filteredApps.length === 0 ? (
        <Card>
          <EmptyState
            icon={<AppWindow size={20} />}
            title="No matching apps"
            description="Try a different search term or clear your filter."
            action={
              <Button variant="secondary" onClick={() => setSearch('')}>
                Clear search
              </Button>
            }
          />
        </Card>
      ) : (
        <div className="g-apps-grid">
          {filteredApps.map((app) => {
            const detailQuery = detailsByAppId.get(app.id)
            const parsed = detailQuery?.data ? parseAppDetails(detailQuery.data) : undefined
            const activeKeyCount = parsed
              ? parsed.keys.filter((k) => !k.revoked_at).length
              : undefined
            const allowedAccounts = parsed?.allowedAccounts ?? []
            const requests7d = parsed?.requestVolume7d?.requests
            const lastActivity = parsed?.lastActivity ?? null

            return (
              <Card
                key={app.id}
                variant="interactive"
                className="g-app-card"
                onClick={() =>
                  void navigate({ to: '/apps/$appId', params: { appId: app.id }, search: { tab: undefined } })
                }
              >
                <div className="g-app-card-head">
                  <div className="g-app-card-title-wrap">
                    <Link
                      to="/apps/$appId"
                      params={{ appId: app.id }}
                      search={{ tab: undefined }}
                      className="g-app-card-title"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {app.name}
                    </Link>
                    <div className="g-app-card-badges">
                      <CopyText value={app.id} display={app.id.slice(0, 12)} label="app ID" />
                      {app.group_name && <Badge size="sm">{app.group_name}</Badge>}
                      {(parsed?.application?.webhook_url || app.webhook_url) && (
                        <Badge size="sm" variant="info">
                          Webhook
                        </Badge>
                      )}
                    </div>
                  </div>
                  {app.disabled && <StatusPill status="disabled" label="Disabled" />}
                </div>

                <div>
                  <span className="g-app-stat-label" style={{ display: 'block', marginBottom: 6 }}>
                    Allowed accounts
                  </span>
                  {detailQuery?.isLoading ? (
                    <Skeleton height={24} width={110} />
                  ) : allowedAccounts.length > 0 ? (
                    <div className="g-app-card-accounts">
                      {allowedAccounts.slice(0, 5).map((acc) => (
                        <span
                          key={acc.id}
                          title={`${acc.name} (${engineLabel(acc.engine)})`}
                        >
                          <ProviderMark engine={acc.engine} size="sm" showTitle={false} />
                        </span>
                      ))}
                      {allowedAccounts.length > 5 && (
                        <Badge size="sm">+{allowedAccounts.length - 5}</Badge>
                      )}
                    </div>
                  ) : (
                    <span className="g-field-hint" style={{ color: 'var(--warn-text)' }}>
                      No accounts allowed yet — grant access to route requests
                    </span>
                  )}
                </div>

                <div className="g-app-card-stats">
                  <div className="g-app-stat">
                    <span className="g-app-stat-label">Keys</span>
                    <span className="g-app-stat-value">
                      {detailQuery?.isLoading ? (
                        <Skeleton height={16} width={36} />
                      ) : activeKeyCount !== undefined ? (
                        activeKeyCount
                      ) : (
                        '—'
                      )}
                    </span>
                  </div>
                  <div className="g-app-stat">
                    <span className="g-app-stat-label">Requests · 7d</span>
                    <span className="g-app-stat-value">
                      {detailQuery?.isLoading ? (
                        <Skeleton height={16} width={44} />
                      ) : (
                        compactNumber(requests7d)
                      )}
                    </span>
                  </div>
                  <div className="g-app-stat">
                    <span className="g-app-stat-label">Last used</span>
                    <span
                      className="g-app-stat-value"
                      title={absoluteTime(lastActivity) || undefined}
                    >
                      {detailQuery?.isLoading ? (
                        <Skeleton height={16} width={54} />
                      ) : lastActivity ? (
                        relativeTime(lastActivity)
                      ) : (
                        'Never'
                      )}
                    </span>
                  </div>
                </div>
              </Card>
            )
          })}
        </div>
      )}

      <AppCreateSheet
        open={createOpen}
        onOpenChange={setCreateOpen}
        api={api}
        onCreated={(created) =>
          void navigate({ to: '/apps/$appId', params: { appId: created.id }, search: { tab: undefined } })
        }
      />
    </>
  )
}
