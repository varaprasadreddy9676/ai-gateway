import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Check, Copy, Edit3, KeyRound, Plus, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import type { Api } from '../../api'
import {
  Badge,
  Button,
  Card,
  ConfirmDialog,
  Dialog,
  EmptyState,
  ErrorCard,
  Field,
  StatusPill,
  TextInput,
} from '../../components'
import { absoluteTime, relativeTime } from '../../lib/format'
import { formatKeyRateLimit, MAX_KEY_RATE_LIMIT, parseRateLimitInput } from './rateLimit'
import type { AdminAppKeyRecord } from './types'

export interface AppKeysTabProps {
  appId: string
  appName: string
  keys: AdminAppKeyRecord[]
  api: Api
}

export function AppKeysTab({ appId, appName, keys, api }: AppKeysTabProps) {
  const queryClient = useQueryClient()
  const [revealedKey, setRevealedKey] = useState<{
    key: string
    prefix: string
    rate_limit_per_minute?: number
  } | null>(null)
  const [rateLimitInput, setRateLimitInput] = useState('0')
  const [editingKey, setEditingKey] = useState<AdminAppKeyRecord | null>(null)
  const [editLimitInput, setEditLimitInput] = useState('0')
  const [editError, setEditError] = useState<unknown>(null)
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState<unknown>(null)

  const parsedCreateLimit = parseRateLimitInput(rateLimitInput)
  const parsedEditLimit = parseRateLimitInput(editLimitInput)

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 1800)
    return () => window.clearTimeout(timer)
  }, [copied])

  const createKeyMutation = useMutation({
    mutationFn: () => {
      if (!parsedCreateLimit.valid) {
        throw new Error(parsedCreateLimit.error)
      }
      return api.createKey(appId, parsedCreateLimit.value)
    },
    onSuccess: async (created) => {
      setError(null)
      setCopied(false)
      setRevealedKey({
        key: created.key,
        prefix: created.prefix,
        rate_limit_per_minute:
          created.rate_limit_per_minute ?? (parsedCreateLimit.valid ? parsedCreateLimit.value : 0),
      })
      setRateLimitInput('0')
      await queryClient.invalidateQueries({ queryKey: ['application-details', appId] })
      await queryClient.invalidateQueries({ queryKey: ['keys', appId] })
      toast.success('API key created')
    },
    onError: (err) => {
      setError(err)
      toast.error(err instanceof Error ? err.message : 'Could not create API key')
    },
  })

  const updateLimitMutation = useMutation({
    mutationFn: async () => {
      if (!editingKey) return
      if (!parsedEditLimit.valid) {
        throw new Error(parsedEditLimit.error)
      }
      return api.updateKey(editingKey.id, parsedEditLimit.value)
    },
    onSuccess: async () => {
      setEditError(null)
      setEditingKey(null)
      await queryClient.invalidateQueries({ queryKey: ['application-details', appId] })
      await queryClient.invalidateQueries({ queryKey: ['keys', appId] })
      toast.success('Key rate limit updated')
    },
    onError: (err) => {
      setEditError(err)
      toast.error(err instanceof Error ? err.message : 'Could not update key rate limit')
    },
  })

  function openEditLimit(k: AdminAppKeyRecord) {
    setEditingKey(k)
    setEditLimitInput(String(k.rate_limit_per_minute ?? 0))
    setEditError(null)
  }

  function handleEditSubmit(e: FormEvent) {
    e.preventDefault()
    if (!parsedEditLimit.valid || updateLimitMutation.isPending) return
    updateLimitMutation.mutate()
  }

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
            disabled={!parsedCreateLimit.valid}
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

          <div style={{ maxWidth: 280 }}>
            <Field
              label="Requests per minute"
              htmlFor="create-key-rate-limit"
              error={!parsedCreateLimit.valid ? parsedCreateLimit.error : undefined}
              hint="0 = unlimited (max 1,000,000) for newly created keys"
            >
              <TextInput
                id="create-key-rate-limit"
                type="number"
                min={0}
                max={MAX_KEY_RATE_LIMIT}
                step={1}
                value={rateLimitInput}
                invalid={!parsedCreateLimit.valid}
                onChange={(e) => setRateLimitInput(e.target.value)}
              />
            </Field>
          </div>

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
                      {!revoked && (
                        <Badge
                          size="sm"
                          variant={k.rate_limit_per_minute && k.rate_limit_per_minute > 0 ? 'info' : 'neutral'}
                        >
                          {formatKeyRateLimit(k.rate_limit_per_minute)}
                        </Badge>
                      )}
                      <StatusPill
                        status={revoked ? 'disabled' : 'connected'}
                        label={revoked ? 'Revoked' : 'Active'}
                      />
                      {!revoked && (
                        <>
                          <Button
                            size="sm"
                            variant="ghost"
                            icon={<Edit3 size={13} aria-hidden="true" />}
                            aria-label={`Edit rate limit for ${k.prefix}••••`}
                            onClick={() => openEditLimit(k)}
                          >
                            Edit limit
                          </Button>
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
                        </>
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
            <span className="g-field-hint">
              Rate limit: <strong>{formatKeyRateLimit(revealedKey.rate_limit_per_minute)}</strong>
            </span>
          </div>
        )}
      </Dialog>

      <Dialog
        open={Boolean(editingKey)}
        onOpenChange={(open) => {
          if (!open && !updateLimitMutation.isPending) setEditingKey(null)
        }}
        size="sm"
        title={editingKey ? `Edit limit for ${editingKey.prefix}••••` : 'Edit key rate limit'}
        description="Limit requests per minute for this key. Set to 0 for unlimited requests."
        footer={
          <>
            <Button
              variant="ghost"
              disabled={updateLimitMutation.isPending}
              onClick={() => setEditingKey(null)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              form="edit-key-limit-form"
              variant="primary"
              disabled={!parsedEditLimit.valid || updateLimitMutation.isPending}
              loading={updateLimitMutation.isPending}
            >
              Save limit
            </Button>
          </>
        }
      >
        <form id="edit-key-limit-form" className="g-form-stack" onSubmit={handleEditSubmit}>
          {Boolean(editError) && (
            <ErrorCard
              title="Could not update limit"
              error={editError}
              onRetry={() => {
                if (parsedEditLimit.valid && !updateLimitMutation.isPending) {
                  updateLimitMutation.mutate()
                }
              }}
            />
          )}
          <Field
            label="Requests per minute"
            htmlFor="edit-key-rate-limit"
            error={!parsedEditLimit.valid ? parsedEditLimit.error : undefined}
            hint="0 = unlimited (max 1,000,000)"
          >
            <TextInput
              id="edit-key-rate-limit"
              type="number"
              min={0}
              max={MAX_KEY_RATE_LIMIT}
              step={1}
              autoFocus
              value={editLimitInput}
              invalid={!parsedEditLimit.valid}
              onChange={(e) => setEditLimitInput(e.target.value)}
            />
          </Field>
        </form>
      </Dialog>
    </>
  )
}
