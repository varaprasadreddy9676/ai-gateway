import { useEffect, useMemo, useState } from 'react'
import { Link, useParams, useSearch } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { AppWindow } from 'lucide-react'
import { createApi } from '../api'
import {
  Badge,
  Button,
  Card,
  CopyText,
  EmptyState,
  ErrorCard,
  PageHeader,
  SkeletonList,
  StatusPill,
  Tabs,
  type TabItem,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { AppAccessTab } from './apps/AppAccessTab'
import { AppActivityTab } from './apps/AppActivityTab'
import { AppKeysTab } from './apps/AppKeysTab'
import { AppQuickStartTab } from './apps/AppQuickStartTab'
import { AppSettingsTab } from './apps/AppSettingsTab'
import { AppWebhooksTab } from './apps/AppWebhooksTab'
import { parseAppDetails } from './apps/types'
import './apps-profiles-playground.css'

type AppDetailTab = 'quickstart' | 'keys' | 'access' | 'activity' | 'webhooks' | 'settings'

export function AppDetailPage() {
  const { appId } = useParams({ from: '/apps/$appId' })
  const search = useSearch({ from: '/apps/$appId' })
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const [tab, setTab] = useState<AppDetailTab>(search.tab ?? 'quickstart')

  useEffect(() => {
    if (search.tab) setTab(search.tab)
  }, [search.tab])

  const detailsQuery = useQuery({
    queryKey: ['application-details', appId],
    queryFn: ({ signal }) => api.applicationDetails(appId, signal),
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

  const parsed = useMemo(
    () => (detailsQuery.data ? parseAppDetails(detailsQuery.data) : undefined),
    [detailsQuery.data],
  )

  const app = parsed?.application
  const activeKeyCount = parsed?.keys.filter((k) => !k.revoked_at).length ?? 0
  const allowedAccountIds = useMemo(
    () => (parsed?.allowedAccounts ?? []).map((a) => a.id),
    [parsed?.allowedAccounts],
  )

  const tabItems: TabItem<AppDetailTab>[] = [
    { value: 'quickstart', label: 'Quick start' },
    {
      value: 'keys',
      label: 'Keys',
      badge: detailsQuery.data ? <Badge size="sm">{activeKeyCount}</Badge> : undefined,
    },
    {
      value: 'access',
      label: 'Access',
      badge: detailsQuery.data ? (
        <Badge size="sm">{allowedAccountIds.length}</Badge>
      ) : undefined,
    },
    { value: 'activity', label: 'Activity' },
    { value: 'webhooks', label: 'Webhooks' },
    { value: 'settings', label: 'Settings' },
  ]

  return (
    <>
      <PageHeader
        title={app?.name ?? 'App details'}
        description="Manage API keys, allowed provider accounts, code snippets, and recent requests."
        breadcrumbs={[
          { label: 'Apps', to: '/apps' },
          { label: app?.name ?? appId },
        ]}
        action={
          <Link to="/apps">
            <Button variant="secondary">Back to apps</Button>
          </Link>
        }
      />

      {app && (
        <div className="g-app-meta-strip">
          <StatusPill
            status={app.disabled ? 'disabled' : 'connected'}
            label={app.disabled ? 'Disabled' : 'Active'}
          />
          {app.group_name && <Badge size="md">{app.group_name}</Badge>}
          <CopyText value={app.id} label="app ID" />
        </div>
      )}

      {Boolean(detailsQuery.error) && (
        <ErrorCard
          title="Could not load app details"
          error={detailsQuery.error}
          onRetry={() => void detailsQuery.refetch()}
        />
      )}

      <Tabs
        items={tabItems}
        value={tab}
        onChange={setTab}
        ariaLabel="App sections"
      />

      {detailsQuery.isLoading ? (
        <Card>
          <SkeletonList rows={5} />
        </Card>
      ) : !app ? (
        <Card>
          <EmptyState
            icon={<AppWindow size={20} />}
            title="App not found"
            description="This app may have been deleted or its ID is invalid."
            action={
              <Link to="/apps">
                <Button variant="secondary">Back to apps</Button>
              </Link>
            }
          />
        </Card>
      ) : (
        <div role="tabpanel" aria-label={tabItems.find((t) => t.value === tab)?.label}>
          {tab === 'quickstart' && (
            <AppQuickStartTab
              appId={app.id}
              keys={parsed?.keys ?? []}
              profiles={profilesQuery.data ?? []}
              profilesLoading={profilesQuery.isLoading}
              onOpenKeysTab={() => setTab('keys')}
            />
          )}

          {tab === 'keys' && (
            <AppKeysTab
              appId={app.id}
              appName={app.name}
              keys={parsed?.keys ?? []}
              api={api}
            />
          )}

          {tab === 'access' && (
            <AppAccessTab
              appId={app.id}
              app={app}
              accounts={accountsQuery.data ?? []}
              accountsLoading={accountsQuery.isLoading}
              accountsError={accountsQuery.error}
              onRetryAccounts={() => void accountsQuery.refetch()}
              allowedAccountIds={allowedAccountIds}
              api={api}
            />
          )}

          {tab === 'activity' && (
            <AppActivityTab
              appId={app.id}
              accounts={accountsQuery.data ?? []}
              api={api}
            />
          )}

          {tab === 'webhooks' && <AppWebhooksTab app={app} api={api} />}

          {tab === 'settings' && (
            <AppSettingsTab app={app} api={api} budgetSpentUsd={parsed?.budgetSpentUsd} />
          )}
        </div>
      )}
    </>
  )
}
