import { useEffect, useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, ShieldCheck } from 'lucide-react'
import { toast } from 'sonner'
import type { Account, Api } from '../../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  ProviderMark,
  SkeletonList,
  StatusPill,
  Switch,
} from '../../components'
import { engineLabel } from '../../lib/engines'
import type { ApplicationWithOptionalFields } from './types'

export interface AppAccessTabProps {
  appId: string
  app?: ApplicationWithOptionalFields
  accounts: Account[]
  accountsLoading: boolean
  accountsError: unknown
  onRetryAccounts: () => void
  allowedAccountIds: string[]
  api: Api
}

function sameIdSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const setA = new Set(a)
  return b.every((id) => setA.has(id))
}

export function AppAccessTab({
  appId,
  app,
  accounts,
  accountsLoading,
  accountsError,
  onRetryAccounts,
  allowedAccountIds,
  api,
}: AppAccessTabProps) {
  const queryClient = useQueryClient()
  const [selectedIds, setSelectedIds] = useState<string[]>(allowedAccountIds)
  const hasWorkspaceMounts = Boolean(app)
  const initialWorkspaceMounts = Boolean(app?.allow_workspaces)
  const initialWorkspaceWrites = Boolean(app?.allow_workspace_writes)
  const [workspaceMounts, setWorkspaceMounts] = useState<boolean>(initialWorkspaceMounts)
  const [workspaceWrites, setWorkspaceWrites] = useState<boolean>(initialWorkspaceWrites)
  const [saveError, setSaveError] = useState<unknown>(null)

  useEffect(() => {
    setSelectedIds(allowedAccountIds)
  }, [allowedAccountIds])

  useEffect(() => {
    setWorkspaceMounts(initialWorkspaceMounts)
    setWorkspaceWrites(initialWorkspaceWrites)
  }, [initialWorkspaceMounts, initialWorkspaceWrites])

  const accountsDirty = useMemo(
    () => !sameIdSet(selectedIds, allowedAccountIds),
    [selectedIds, allowedAccountIds],
  )
  const mountsDirty =
    hasWorkspaceMounts &&
    (workspaceMounts !== initialWorkspaceMounts || workspaceWrites !== initialWorkspaceWrites)
  const isDirty = accountsDirty || mountsDirty

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (accountsDirty) {
        await api.allowAccounts(appId, selectedIds)
      }
      if (mountsDirty && app) {
        await api.request(`/admin/v1/applications/${encodeURIComponent(appId)}`, {
          method: 'PUT',
          body: JSON.stringify({
            name: app.name,
            ...(app.group_name ? { group_name: app.group_name } : {}),
            disabled: app.disabled,
            allow_workspaces: workspaceMounts,
            allow_workspace_writes: workspaceWrites,
            ...(app.max_inflight !== undefined ? { max_inflight: app.max_inflight } : {}),
            ...(app.priority !== undefined ? { priority: app.priority } : {}),
          }),
        })
      }
    },
    onSuccess: async () => {
      setSaveError(null)
      await queryClient.invalidateQueries({ queryKey: ['application-details', appId] })
      await queryClient.invalidateQueries({ queryKey: ['allowed-accounts', appId] })
      await queryClient.invalidateQueries({ queryKey: ['applications'] })
      toast.success('App access updated')
    },
    onError: (err) => {
      setSaveError(err)
      toast.error(err instanceof Error ? err.message : 'Could not save access changes')
    },
  })

  function toggleAccount(id: string, checked: boolean) {
    setSelectedIds((prev) =>
      checked ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((item) => item !== id),
    )
  }

  function discardChanges() {
    setSelectedIds(allowedAccountIds)
    setWorkspaceMounts(initialWorkspaceMounts)
    setWorkspaceWrites(initialWorkspaceWrites)
    setSaveError(null)
  }

  return (
    <div className="g-form-stack">
      {Boolean(saveError) && (
        <ErrorCard
          title="Could not save access"
          error={saveError}
          onRetry={() => {
            if (!saveMutation.isPending) saveMutation.mutate()
          }}
        />
      )}

      <Card
        title="Allowed accounts"
        description="Only toggled-on accounts can serve requests from this app. Requests fail with a permission error when zero accounts are enabled."
        action={
          accounts.length > 0 ? (
            <div className="g-row-wrap">
              <Button
                variant="ghost"
                size="sm"
                disabled={selectedIds.length === accounts.length}
                onClick={() => setSelectedIds(accounts.map((a) => a.id))}
              >
                Allow all
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={selectedIds.length === 0}
                onClick={() => setSelectedIds([])}
              >
                Clear all
              </Button>
            </div>
          ) : undefined
        }
      >
        {!accountsLoading && accounts.length > 0 && selectedIds.length === 0 && (
          <div className="g-notice-inline is-warn" style={{ marginBottom: 'var(--space-3)' }}>
            <span className="g-notice-lead">
              <AlertTriangle size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
              <span>
                No accounts are allowed for this app yet. Requests using its keys will be rejected until you turn on at least one account below.
              </span>
            </span>
          </div>
        )}
        {Boolean(accountsError) ? (
          <ErrorCard
            title="Could not load accounts"
            error={accountsError}
            onRetry={onRetryAccounts}
          />
        ) : accountsLoading ? (
          <SkeletonList rows={4} />
        ) : accounts.length === 0 ? (
          <EmptyState
            icon={<ShieldCheck size={20} />}
            title="No accounts connected"
            description="Connect at least one account before granting access to this app."
            action={
              <Link to="/accounts">
                <Button variant="primary">Connect account</Button>
              </Link>
            }
          />
        ) : (
          <div className="g-list-rows">
            {accounts.map((account) => {
              const checked = selectedIds.includes(account.id)
              return (
                <div className="g-list-row" key={account.id}>
                  <div className="g-list-row-main">
                    <ProviderMark engine={account.engine} size="md" />
                    <div className="g-list-row-text">
                      <label
                        htmlFor={`access-account-${account.id}`}
                        className="g-list-row-title"
                        style={{ cursor: 'pointer' }}
                      >
                        {account.name}
                      </label>
                      <span className="g-list-row-sub">
                        <span>{engineLabel(account.engine)}</span>
                        <span aria-hidden="true">·</span>
                        <span>{account.auth_method === 'subscription' ? 'Subscription' : 'API key'}</span>
                        {account.group_name && (
                          <>
                            <span aria-hidden="true">·</span>
                            <span>{account.group_name}</span>
                          </>
                        )}
                      </span>
                    </div>
                  </div>

                  <div className="g-list-row-end">
                    <StatusPill
                      status={account.enabled ? account.health : 'disabled'}
                      enabled={account.enabled}
                      detail={account.health_detail}
                    />
                    <Switch
                      checked={checked}
                      onCheckedChange={(next) => toggleAccount(account.id, next)}
                      id={`access-account-${account.id}`}
                      ariaLabel={account.name}
                    />
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </Card>

      {hasWorkspaceMounts && (
        <Card
          title="Workspace mounts"
          description="Control whether agent tasks for this app may mount host workspace directories."
        >
          <div className="g-form-stack">
            <Switch
              checked={workspaceMounts}
              onCheckedChange={(next) => {
                setWorkspaceMounts(next)
                if (!next) setWorkspaceWrites(false)
              }}
              label="Allow workspace mounts"
              description="Read-only access to directories under the gateway's workspace root. Only enable this for trusted apps."
            />
            <Switch
              checked={workspaceWrites}
              onCheckedChange={setWorkspaceWrites}
              disabled={!workspaceMounts}
              label="Allow writable workspace mounts"
              description="Lets the agent modify files in the mounted directory. Only enable this for trusted apps, and mount working copies rather than your only checkout."
            />
          </div>
        </Card>
      )}

      {isDirty && (
        <div className="g-access-save-bar" role="region" aria-label="Unsaved access changes">
          <span className="g-list-row-sub">
            <strong>{selectedIds.length}</strong>{' '}
            {selectedIds.length === 1 ? 'account' : 'accounts'} selected · Unsaved changes
          </span>
          <div className="g-list-row-end">
            <Button
              variant="ghost"
              size="sm"
              disabled={saveMutation.isPending}
              onClick={discardChanges}
            >
              Discard
            </Button>
            <Button
              variant="primary"
              size="sm"
              loading={saveMutation.isPending}
              onClick={() => saveMutation.mutate()}
            >
              Save changes
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
