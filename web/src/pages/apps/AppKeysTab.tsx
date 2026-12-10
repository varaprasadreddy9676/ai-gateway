import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Check, Copy, KeyRound, Plus, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import type { Api } from '../../api'
import {
  Button,
  Card,
  ConfirmDialog,
  Dialog,
  EmptyState,
  ErrorCard,
  StatusPill,
} from '../../components'
import { absoluteTime, relativeTime } from '../../lib/format'
import type { AdminAppKeyRecord } from './types'

export interface AppKeysTabProps {
  appId: string
  appName: string
  keys: AdminAppKeyRecord[]
  api: Api
}

export function AppKeysTab({ appId, appName, keys, api }: AppKeysTabProps) {
  const queryClient = useQueryClient()
  const [revealedKey, setRevealedKey] = useState<{ key: string; prefix: string } | null>(null)
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState<unknown>(null)

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 1800)
    return () => window.clearTimeout(timer)
  }, [copied])

  const createKeyMutation = useMutation({
    mutationFn: () => api.createKey(appId),
    onSuccess: async (created) => {
      setError(null)
      setCopied(false)
      setRevealedKey({ key: created.key, prefix: created.prefix })
      await queryClient.invalidateQueries({ queryKey: ['application-details', appId] })
      await queryClient.invalidateQueries({ queryKey: ['keys', appId] })
      toast.success('API key created')
    },
    onError: (err) => {
      setError(err)
      toast.error(err instanceof Error ? err.message : 'Could not create API key')
    },
  })

  async function handleRevoke(keyId: string) {
    try {
      await api.revokeKey(keyId)
      await queryClient.invalidateQueries({ queryKey: ['application-details', appId] })
      await queryClient.invalidateQueries({ queryKey: ['keys', appId] })
      await queryClient.invalidateQueries({ queryKey: ['applications'] })
      toast.success('API key revoked')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not revoke API key')
      throw err
    }
  }

  async function copyCreatedKey() {
    if (!revealedKey) return
    try {
      await navigator.clipboard.writeText(revealedKey.key)
      setCopied(true)
      toast.success('API key copied')
    } catch {
      toast.error('Could not copy key to clipboard')
    }
  }

  return (
    <>
      <Card
        title="API keys"
        description={`Keys authenticate requests from ${appName}. Full key values are shown only once at creation.`}
        action={
          <Button
            variant="primary"
            icon={<Plus size={15} />}
            loading={createKeyMutation.isPending}
            onClick={() => createKeyMutation.mutate()}
          >
            Create key
          </Button>
        }
      >
        <div className="g-form-stack">
          {Boolean(error) && (
            <ErrorCard
              title="Could not create key"
              error={error}
              onRetry={() => {
                if (!createKeyMutation.isPending) createKeyMutation.mutate()
              }}
            />
          )}

          {keys.length === 0 ? (
            <EmptyState
              icon={<KeyRound size={20} />}
              title="No API keys yet"
              description="Create a key to let this app authenticate requests to the gateway."
              action={
                <Button
                  variant="primary"
                  icon={<Plus size={15} />}
                  loading={createKeyMutation.isPending}
                  onClick={() => createKeyMutation.mutate()}
                >
                  Create key
                </Button>
              }
            />
          ) : (
            <div className="g-list-rows">
              {keys.map((k) => {
                const revoked = Boolean(k.revoked_at)
                return (
                  <div className="g-list-row" key={k.id}>
                    <div className="g-list-row-main">
                      <KeyRound size={16} color="var(--text-3)" aria-hidden="true" />
                      <div className="g-list-row-text">
                        <span className="g-list-row-title g-mono">{k.prefix}••••</span>
                        <span className="g-list-row-sub">
                          <span title={absoluteTime(k.created_at) || undefined}>
                            Created {k.created_at ? relativeTime(k.created_at) : '—'}
                          </span>
                          <span aria-hidden="true">·</span>
                          <span title={absoluteTime(k.last_used_at) || undefined}>
                            {k.last_used_at ? `Last used ${relativeTime(k.last_used_at)}` : 'Never used'}
                          </span>
                        </span>
                      </div>
                    </div>

                    <div className="g-list-row-end">
                      <StatusPill
                        status={revoked ? 'disabled' : 'connected'}
                        label={revoked ? 'Revoked' : 'Active'}
                      />
                      {!revoked && (
                        <ConfirmDialog
                          title={`Revoke key ${k.prefix}••••?`}
                          description="Any service or script using this key will immediately stop working."
                          trigger={
                            <>
                              <Trash2 size={13} aria-hidden="true" />
                              Revoke
                            </>
                          }
                          triggerVariant="danger"
                          triggerSize="sm"
                          confirmLabel="Revoke key"
                          onConfirm={() => handleRevoke(k.id)}
                        />
                      )}
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </div>
      </Card>

      <Dialog
        open={Boolean(revealedKey)}
        onOpenChange={(open) => {
          if (!open) setRevealedKey(null)
        }}
        size="md"
        title="Copy your new API key"
        description="Store this key somewhere safe before closing this dialog."
        footer={
          <>
            <Button
              variant="secondary"
              icon={copied ? <Check size={14} /> : <Copy size={14} />}
              onClick={() => void copyCreatedKey()}
            >
              {copied ? 'Copied' : 'Copy key'}
            </Button>
            <Button variant="primary" onClick={() => setRevealedKey(null)}>
              Done
            </Button>
          </>
        }
      >
        {revealedKey && (
          <div className="g-key-once-box">
            <div className="g-notice-inline is-warn">
              <span className="g-notice-lead">
                <AlertTriangle size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
                <span>
                  You won&apos;t see this again. The gateway only stores a one-way hash after this
                  dialog closes.
                </span>
              </span>
            </div>
            <div className="g-key-once-value" aria-label="Generated API key">
              {revealedKey.key}
            </div>
          </div>
        )}
      </Dialog>
    </>
  )
}
