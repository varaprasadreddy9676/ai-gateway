import { useEffect, useState, type FormEvent } from 'react'
import { Check, Copy, ExternalLink, KeyRound, LoaderCircle } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { Account, LoginSession } from '../../api'
import { Button, ErrorCard, Field, ProviderMark, Sheet, TextInput } from '../../components'
import { engineLabel } from '../../lib/engines'
import { useApi } from '../system/shared'

export interface ReconnectAccountSheetProps {
  account: Account
  open: boolean
  onOpenChange: (open: boolean) => void
}

const TERMINAL_STATUSES = new Set(['succeeded', 'failed', 'expired', 'cancelled', 'canceled'])
const FIFTEEN_MINUTES_MS = 15 * 60 * 1000

function formatCountdown(deadlineMs: number, nowMs: number): { text: string; expired: boolean } {
  const remaining = Math.max(0, deadlineMs - nowMs)
  const totalSeconds = Math.ceil(remaining / 1000)
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  return {
    text: `${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}`,
    expired: remaining <= 0,
  }
}

export function ReconnectAccountSheet({
  account,
  open,
  onOpenChange,
}: ReconnectAccountSheetProps) {
  const api = useApi()
  const queryClient = useQueryClient()

  const [session, setSession] = useState<LoginSession | null>(null)
  const [deadlineMs, setDeadlineMs] = useState<number>(() => Date.now() + FIFTEEN_MINUTES_MS)
  const [nowMs, setNowMs] = useState<number>(() => Date.now())
  const [code, setCode] = useState('')
  const [codeSubmitted, setCodeSubmitted] = useState(false)
  const [apiKey, setApiKey] = useState('')
  const [copiedCode, setCopiedCode] = useState(false)
  const [copiedUrl, setCopiedUrl] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isSubscription =
    account.auth_method === 'subscription' &&
    (account.engine === 'codex' || account.engine === 'claude_code')

  // Reset local state whenever sheet opens
  useEffect(() => {
    if (!open) return
    setSession(null)
    setCode('')
    setCodeSubmitted(false)
    setApiKey('')
    setError(null)
    setBusy(false)
    setCopiedCode(false)
    setCopiedUrl(false)
  }, [open, account.id])

  // Poll login session while active
  useEffect(() => {
    const sessionId = session?.id
    if (!open || !sessionId) return
    if (session?.status && TERMINAL_STATUSES.has(session.status)) return

    const abort = new AbortController()
    let active = true

    const poll = async () => {
      while (active) {
        try {
          const next = await api.getLogin(sessionId, abort.signal)
          if (!active) break
          setSession(next)
          if (next.status === 'succeeded') {
            await Promise.all([
              queryClient.invalidateQueries({ queryKey: ['accounts'] }),
              queryClient.invalidateQueries({ queryKey: ['account-details', account.id] }),
            ])
            toast.success(`${account.name} reconnected`)
            onOpenChange(false)
            break
          }
          if (TERMINAL_STATUSES.has(next.status)) break
        } catch (err) {
          if (active && (err as Error).name !== 'AbortError') {
            setError(err instanceof Error ? err.message : 'Could not check sign-in status.')
          }
          break
        }
        await new Promise((resolve) => window.setTimeout(resolve, 1500))
      }
    }

    void poll()
    return () => {
      active = false
      abort.abort()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [account.id, account.name, api, onOpenChange, open, queryClient, session?.id])

  useEffect(() => {
    if (!open || !session?.id || TERMINAL_STATUSES.has(session.status)) return
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [open, session?.id, session?.status])

  async function handleStartLogin() {
    setBusy(true)
    setError(null)
    try {
      const started = await api.startLogin(account.id)
      const createdAtMs = started.session.created_at
        ? new Date(started.session.created_at).getTime()
        : Date.now()
      setDeadlineMs((Number.isFinite(createdAtMs) ? createdAtMs : Date.now()) + FIFTEEN_MINUTES_MS)
      setNowMs(Date.now())
      setSession(started.session)
      setCode('')
      setCodeSubmitted(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not start sign-in.')
    } finally {
      setBusy(false)
    }
  }

  async function handleSubmitCode(e: FormEvent) {
    e.preventDefault()
    if (!session?.id || !code.trim()) return
    setBusy(true)
    setError(null)
    try {
      await api.loginInput(session.id, code.trim())
      setCode('')
      setCodeSubmitted(true)
      toast.success('Code submitted')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not submit code.')
    } finally {
      setBusy(false)
    }
  }

  async function submitApiKey() {
    const trimmed = apiKey.trim()
    if (!trimmed) {
      setError('Paste an API key to update credentials.')
      return
    }
    setBusy(true)
    setError(null)
    try {
      await api.setCredentials(account.id, trimmed)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['accounts'] }),
        queryClient.invalidateQueries({ queryKey: ['account-details', account.id] }),
      ])
      toast.success('API key updated')
      onOpenChange(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not update credentials.')
    } finally {
      setBusy(false)
    }
  }

  function handleSubmitApiKey(e: FormEvent) {
    e.preventDefault()
    void submitApiKey()
  }

  async function handleClose() {
    if (session?.id && !TERMINAL_STATUSES.has(session.status)) {
      await api.cancelLogin(session.id).catch(() => undefined)
      await queryClient.invalidateQueries({ queryKey: ['accounts'] })
    }
    onOpenChange(false)
  }

  async function copyValue(value: string, kind: 'code' | 'url') {
    try {
      await navigator.clipboard.writeText(value)
      if (kind === 'code') {
        setCopiedCode(true)
        toast.success('Device code copied')
        window.setTimeout(() => setCopiedCode(false), 1800)
      } else {
        setCopiedUrl(true)
        toast.success('Sign-in link copied')
        window.setTimeout(() => setCopiedUrl(false), 1800)
      }
    } catch {
      toast.error('Could not copy to clipboard')
    }
  }

  const loginFailed = session?.status === 'failed' || session?.status === 'expired'
  const countdown = formatCountdown(deadlineMs, nowMs)

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next) void handleClose()
      }}
      title={`Reconnect ${account.name}`}
      description={
        isSubscription
          ? `Refresh your ${engineLabel(account.engine)} sign-in session.`
          : account.auth_method === 'api_key'
            ? `Replace the stored API key for ${engineLabel(account.engine)}.`
            : `${engineLabel(account.engine)} uses no credentials.`
      }
      footer={
        isSubscription ? (
          <>
            <Button variant="ghost" onClick={() => void handleClose()}>
              {session ? 'Cancel sign-in' : 'Close'}
            </Button>
            {(!session || loginFailed) && (
              <Button variant="primary" loading={busy} onClick={() => void handleStartLogin()}>
                {session ? 'Try again' : 'Start sign-in'}
              </Button>
            )}
          </>
        ) : account.auth_method === 'api_key' ? (
          <>
            <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" form="reconnect-api-key-form" variant="primary" loading={busy}>
              Save API key
            </Button>
          </>
        ) : (
          <Button variant="primary" onClick={() => onOpenChange(false)}>
            Close
          </Button>
        )
      }
    >
      <div className="g-stack">
        <div className="g-row-wrap">
          <ProviderMark engine={account.engine} size="md" showTitle={false} />
          <div>
            <div style={{ fontWeight: 600, fontSize: 'var(--text-sm)' }}>{account.name}</div>
            <div className="g-hint-sm">{engineLabel(account.engine)}</div>
          </div>
        </div>

        {error && (
          <ErrorCard
            title="Reconnect failed"
            error={error}
            onRetry={() => {
              if (busy) return
              if (isSubscription) {
                void handleStartLogin()
              } else if (account.auth_method === 'api_key') {
                void submitApiKey()
              } else {
                setError(null)
              }
            }}
          />
        )}

        {isSubscription ? (
          !session ? (
            <div className="g-notice-box">
              <span>
                Start a fresh official sign-in session to refresh this account&apos;s credentials.
                Existing settings and app permissions stay unchanged.
              </span>
            </div>
          ) : (
            <div className="g-stack">
              <div className="g-waiting-banner" role="status">
                <div className="g-waiting-banner-left">
                  {!loginFailed && <LoaderCircle size={16} className="g-spin" aria-hidden="true" />}
                  <span>
                    {loginFailed
                      ? 'Sign-in did not complete. Start a new session to try again.'
                      : account.engine === 'codex'
                        ? 'Waiting for you to approve…'
                        : codeSubmitted
                          ? 'Code submitted. Waiting for sign-in to complete…'
                          : 'Waiting for you to complete sign-in…'}
                  </span>
                </div>
                {account.engine === 'codex' && !loginFailed && (
                  <span className="g-countdown">
                    {countdown.expired ? 'Expired' : `${countdown.text} left`}
                  </span>
                )}
              </div>

              {session.verification_url && (
                <div className="g-stack-sm">
                  <span className="g-field-label">1. Open the sign-in link</span>
                  <div className="g-row-wrap">
                    <a
                      href={session.verification_url}
                      target="_blank"
                      rel="noreferrer"
                      className="g-btn g-btn-secondary g-btn-md"
                    >
                      <ExternalLink size={15} aria-hidden="true" />
                      <span>
                        {account.engine === 'claude_code'
                          ? 'Open claude.ai sign-in'
                          : 'Open Codex sign-in'}
                      </span>
                    </a>
                    <Button
                      variant="ghost"
                      size="md"
                      icon={copiedUrl ? <Check size={14} /> : <Copy size={14} />}
                      onClick={() => void copyValue(session.verification_url!, 'url')}
                    >
                      {copiedUrl ? 'Copied link' : 'Copy link'}
                    </Button>
                  </div>
                </div>
              )}

              {account.engine === 'codex' && session.user_code && (
                <div className="g-device-code-box">
                  <span className="g-field-label">2. Enter this device code</span>
                  <code className="g-device-code-value">{session.user_code}</code>
                  <Button
                    variant="secondary"
                    size="sm"
                    icon={copiedCode ? <Check size={14} /> : <Copy size={14} />}
                    onClick={() => void copyValue(session.user_code!, 'code')}
                  >
                    {copiedCode ? 'Copied code' : 'Copy code'}
                  </Button>
                </div>
              )}

              {account.engine === 'claude_code' && (
                <form className="g-stack-sm" onSubmit={(e) => void handleSubmitCode(e)}>
                  <Field
                    label="2. Authorization code"
                    htmlFor="reconnect-claude-code"
                    hint="Paste the code claude.ai shows after approving."
                  >
                    <div className="g-row-wrap">
                      <div style={{ flex: '1 1 220px', minWidth: 0 }}>
                        <TextInput
                          id="reconnect-claude-code"
                          value={code}
                          onChange={(e) => setCode(e.target.value)}
                          placeholder="Paste the code claude.ai shows"
                          autoComplete="off"
                        />
                      </div>
                      <Button
                        type="submit"
                        variant="primary"
                        loading={busy}
                        disabled={!code.trim()}
                      >
                        Submit
                      </Button>
                    </div>
                  </Field>
                </form>
              )}

              {session.output && (
                <details className="g-log-details">
                  <summary>Sign-in output</summary>
                  <pre className="g-log-pre">{session.output}</pre>
                </details>
              )}
            </div>
          )
        ) : account.auth_method === 'api_key' ? (
          <form
            id="reconnect-api-key-form"
            className="g-stack"
            onSubmit={(e) => void handleSubmitApiKey(e)}
          >
            <Field
              label="New API key"
              htmlFor="reconnect-api-key"
              required
              hint="Your new key is encrypted on the gateway and replaces the previous key."
            >
              <TextInput
                id="reconnect-api-key"
                type="password"
                allowReveal
                autoComplete="new-password"
                required
                autoFocus
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="Paste API key"
                iconLeft={<KeyRound size={15} />}
              />
            </Field>
          </form>
        ) : (
          <div className="g-notice-box">
            <span>
              This account is configured without authentication. Use Test connection to check
              reachability.
            </span>
          </div>
        )}
      </div>
    </Sheet>
  )
}
