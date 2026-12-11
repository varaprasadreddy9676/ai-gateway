import { useEffect, useRef, useState, type FormEvent } from 'react'
import { motion, useReducedMotion } from 'motion/react'
import {
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  ExternalLink,
  KeyRound,
  LoaderCircle,
  ShieldCheck,
} from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { Account, EngineDescriptor, LoginSession } from '../../api'
import {
  Badge,
  Button,
  ErrorCard,
  Field,
  ProviderMark,
  SchemaConfigEditor,
  SegmentedControl,
  Sheet,
  StatusPill,
  TextInput,
  ThinkingOrb,
} from '../../components'
import {
  CUSTOM_ENGINE_DOC_URL,
  CUSTOM_ENGINE_FIELDS_HINT,
  cliApiKeyEnvHint,
  customEngineTemplate,
  engineLabel,
  isModelEngine,
  parseExtraHeadersJson,
  useEngineRegistry,
} from '../../lib/engines'
import { authMethodLabel, useApi } from '../system/shared'

export interface ConnectAccountSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onConnected?: (account: Account) => void
}

type ProviderDef = {
  engine: string
  defaultAuth: 'subscription' | 'api_key' | 'none'
  signInNote: string
  badge?: string
}

function providerFromDescriptor(desc: EngineDescriptor): ProviderDef {
  const caps = new Set(desc.capabilities ?? [])
  const badgeByName: Record<string, string> = {
    codex: 'Device code',
    claude_code: 'Auth code',
    agy: 'API key',
    custom: 'Custom CLI',
  }
  const defaultAuth: ProviderDef['defaultAuth'] =
    desc.name === 'codex' || desc.name === 'claude_code'
      ? 'subscription'
      : caps.has('api_key') || desc.kind === 'model' || desc.name === 'agy' || desc.name === 'custom'
        ? 'api_key'
        : caps.has('subscription')
          ? 'subscription'
          : 'none'
  return {
    engine: desc.name,
    defaultAuth,
    signInNote: desc.description || `Connect a ${desc.display_name} account.`,
    badge: badgeByName[desc.name],
  }
}

const AGENT_ORDER = new Map<string, number>([
  ['codex', 0],
  ['claude_code', 1],
  ['agy', 2],
  ['custom', 3],
])

const TERMINAL_LOGIN_STATUSES = new Set([
  'succeeded',
  'failed',
  'expired',
  'cancelled',
  'canceled',
])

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

export function ConnectAccountSheet({
  open,
  onOpenChange,
  onConnected,
}: ConnectAccountSheetProps) {
  const api = useApi()
  const queryClient = useQueryClient()
  const reducedMotion = useReducedMotion()

  const [step, setStep] = useState<1 | 2 | 3>(1)
  const [apiProvidersOpen, setApiProvidersOpen] = useState(false)

  const [engine, setEngine] = useState('codex')
  const [authMethod, setAuthMethod] = useState<'subscription' | 'api_key' | 'none'>('subscription')
  const [name, setName] = useState('')
  const [group, setGroup] = useState('')
  const [concurrency, setConcurrency] = useState('1')
  const [baseUrl, setBaseUrl] = useState('')
  const [extraHeadersText, setExtraHeadersText] = useState('')
  const [customConfigText, setCustomConfigText] = useState(() => customEngineTemplate('api_key'))
  const [apiKey, setApiKey] = useState('')

  const [createdAccount, setCreatedAccount] = useState<Account | null>(null)
  const [session, setSession] = useState<LoginSession | null>(null)
  const [deadlineMs, setDeadlineMs] = useState<number>(() => Date.now() + FIFTEEN_MINUTES_MS)
  const [nowMs, setNowMs] = useState<number>(() => Date.now())
  const [code, setCode] = useState('')
  const [codeSubmitted, setCodeSubmitted] = useState(false)
  const [copiedCode, setCopiedCode] = useState(false)
  const [copiedUrl, setCopiedUrl] = useState(false)

  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState(false)

  const [testState, setTestState] = useState<'idle' | 'testing' | 'queued' | 'connected' | 'failed'>('idle')
  const [testDetail, setTestDetail] = useState<string | null>(null)

  const cancellingRef = useRef(false)
  const openRef = useRef(open)
  openRef.current = open

  function resetWizard() {
    setStep(1)
    setApiProvidersOpen(false)
    setEngine('codex')
    setAuthMethod('subscription')
    setName('')
    setGroup('')
    setConcurrency('1')
    setBaseUrl('')
    setExtraHeadersText('')
    setCustomConfigText(customEngineTemplate('api_key'))
    setApiKey('')
    setCreatedAccount(null)
    setSession(null)
    setDeadlineMs(Date.now() + FIFTEEN_MINUTES_MS)
    setNowMs(Date.now())
    setCode('')
    setCodeSubmitted(false)
    setCopiedCode(false)
    setCopiedUrl(false)
    setBusy(false)
    setError(null)
    setDone(false)
    setTestState('idle')
    setTestDetail(null)
    cancellingRef.current = false
  }

  // Poll interactive login session while on Step 3
  useEffect(() => {
    const sessionId = session?.id
    if (!open || !sessionId || done) return
    if (session?.status && TERMINAL_LOGIN_STATUSES.has(session.status)) return

    const abort = new AbortController()
    let active = true

    const poll = async () => {
      while (active) {
        try {
          const next = await api.getLogin(sessionId, abort.signal)
          if (!active) break
          setSession(next)
          if (next.status === 'succeeded') {
            setDone(true)
            setError(null)
            void queryClient.invalidateQueries({ queryKey: ['accounts'] })
            toast.success('Account connected')
            if (createdAccount) onConnected?.(createdAccount)
            break
          }
          if (TERMINAL_LOGIN_STATUSES.has(next.status)) {
            break
          }
        } catch (err) {
          if (active && (err as Error).name !== 'AbortError') {
            setError(err instanceof Error ? err.message : 'Failed to check sign-in status.')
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
  }, [api, done, open, queryClient, session?.id])

  // 15-minute live countdown ticker for Codex device code
  useEffect(() => {
    if (!open || step !== 3 || done || authMethod !== 'subscription') return
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [authMethod, done, open, step])

  async function handleCancelAndClose() {
    if (done) {
      resetWizard()
      onOpenChange(false)
      return
    }
    if (cancellingRef.current) return
    cancellingRef.current = true
    setBusy(true)

    try {
      if (session?.id && !TERMINAL_LOGIN_STATUSES.has(session.status)) {
        await api.cancelLogin(session.id).catch(() => undefined)
      }
      if (createdAccount?.id) {
        await api.deleteAccount(createdAccount.id).catch(() => undefined)
        await queryClient.invalidateQueries({ queryKey: ['accounts'] })
        toast.message('Sign-in cancelled')
      }
    } finally {
      resetWizard()
      onOpenChange(false)
    }
  }

  function selectProvider(provider: ProviderDef) {
    setEngine(provider.engine)
    setAuthMethod(provider.defaultAuth)
    if (provider.engine === 'custom') {
      setCustomConfigText(customEngineTemplate(provider.defaultAuth))
    }
    setError(null)
    setStep(2)
  }

  function parseCustomConfigOrError(): Record<string, unknown> | null {
    try {
      const parsed = JSON.parse(customConfigText.trim() || '{}') as unknown
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        setError('Custom CLI configuration must be a JSON object.')
        return null
      }
      return parsed as Record<string, unknown>
    } catch (err) {
      setError(
        `Invalid custom CLI config JSON: ${err instanceof Error ? err.message : String(err)}`,
      )
      return null
    }
  }

  async function startSubscriptionLogin() {
    const trimmedName = name.trim()
    if (!trimmedName) {
      setError('Give this account a recognizable name before continuing.')
      return
    }
    setError(null)

    let customConfig: Record<string, unknown> = {}
    if (engine === 'custom') {
      const parsed = parseCustomConfigOrError()
      if (!parsed) return
      customConfig = parsed
      if (
        authMethod === 'subscription' &&
        (!Array.isArray(customConfig.login_command) || customConfig.login_command.length === 0)
      ) {
        setError('Subscription sign-in requires login_command in the custom CLI configuration.')
        return
      }
    }

    if (isModelEngine(engine, registryEngines)) {
      try {
        parseExtraHeadersJson(extraHeadersText)
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Extra headers must be valid JSON.')
        return
      }
    }

    if (authMethod === 'api_key') {
      setStep(3)
      return
    }

    if (authMethod === 'none') {
      setBusy(true)
      try {
        const config: Record<string, unknown> = { ...customConfig }
        if (engine !== 'custom' && baseUrl.trim()) {
          config.base_url = baseUrl.trim()
        }
        if (isModelEngine(engine, registryEngines)) {
          const headers = parseExtraHeadersJson(extraHeadersText)
          if (headers) config.extra_headers = headers
        }
        const account =
          createdAccount ??
          (await api.createAccount({
            name: trimmedName,
            engine,
            auth_method: 'none',
            enabled: true,
            max_concurrency: Math.max(1, Math.min(100, Number(concurrency) || 1)),
            group_name: group.trim() || undefined,
            config,
          }))
        setCreatedAccount(account)
        await queryClient.invalidateQueries({ queryKey: ['accounts'] })
        setDone(true)
        toast.success('Account connected')
        onConnected?.(account)
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Could not create account.')
      } finally {
        setBusy(false)
      }
      return
    }

    // Subscription login: create account + start login session
    setBusy(true)
    try {
      const account =
        createdAccount ??
        (await api.createAccount({
          name: trimmedName,
          engine,
          auth_method: 'subscription',
          enabled: true,
          max_concurrency: Math.max(1, Math.min(100, Number(concurrency) || 1)),
          group_name: group.trim() || undefined,
          config: customConfig,
        }))
      setCreatedAccount(account)
      void queryClient.invalidateQueries({ queryKey: ['accounts'] })

      const started = await api.startLogin(account.id)
      const createdAtMs = started.session.created_at
        ? new Date(started.session.created_at).getTime()
        : Date.now()
      setDeadlineMs((Number.isFinite(createdAtMs) ? createdAtMs : Date.now()) + FIFTEEN_MINUTES_MS)
      setNowMs(Date.now())
      setSession(started.session)
      setCode('')
      setCodeSubmitted(false)
      setStep(3)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not start sign-in.')
    } finally {
      setBusy(false)
    }
  }

  function handleDetailsSubmit(e: FormEvent) {
    e.preventDefault()
    void startSubscriptionLogin()
  }

  async function handleRetryLogin() {
    if (!createdAccount) return
    setBusy(true)
    setError(null)
    try {
      const started = await api.startLogin(createdAccount.id)
      const createdAtMs = started.session.created_at
        ? new Date(started.session.created_at).getTime()
        : Date.now()
      setDeadlineMs((Number.isFinite(createdAtMs) ? createdAtMs : Date.now()) + FIFTEEN_MINUTES_MS)
      setNowMs(Date.now())
      setSession(started.session)
      setCode('')
      setCodeSubmitted(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not restart sign-in.')
    } finally {
      setBusy(false)
    }
  }

  async function handleSubmitClaudeCode(e: FormEvent) {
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
      setError(err instanceof Error ? err.message : 'Could not submit authorization code.')
    } finally {
      setBusy(false)
    }
  }

  async function submitApiKey() {
    const trimmedKey = apiKey.trim()
    const isOllama = engine === 'ollama'
    if (!trimmedKey && !isOllama) {
      setError('Paste an API key to continue.')
      return
    }

    setBusy(true)
    setError(null)
    try {
      const effectiveMethod = !trimmedKey && isOllama ? 'none' : 'api_key'
      let config: Record<string, unknown> = {}
      if (engine === 'custom') {
        const parsed = parseCustomConfigOrError()
        if (!parsed) {
          setBusy(false)
          return
        }
        config = parsed
      } else {
        if (baseUrl.trim()) {
          config.base_url = baseUrl.trim()
        }
        if (isModelEngine(engine, registryEngines)) {
          const headers = parseExtraHeadersJson(extraHeadersText)
          if (headers) config.extra_headers = headers
        }
      }

      const account =
        createdAccount ??
        (await api.createAccount({
          name: name.trim(),
          engine,
          auth_method: effectiveMethod,
          enabled: true,
          max_concurrency: Math.max(1, Math.min(100, Number(concurrency) || 1)),
          group_name: group.trim() || undefined,
          config,
        }))
      setCreatedAccount(account)

      if (trimmedKey) {
        await api.setCredentials(account.id, trimmedKey)
      }

      await queryClient.invalidateQueries({ queryKey: ['accounts'] })
      setDone(true)
      toast.success('Account connected')
      onConnected?.(account)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not save credentials.')
    } finally {
      setBusy(false)
    }
  }

  function handleSubmitApiKey(e: FormEvent) {
    e.preventDefault()
    void submitApiKey()
  }

  async function handleRunTest() {
    if (!createdAccount) return
    setTestState('testing')
    setTestDetail(null)
    try {
      await api.testAccount(createdAccount.id)
      setTestState('queued')
      setTestDetail('Health check queued. Checking connection status…')
      toast.success('Connection test queued')

      // Briefly poll account list so the user sees the result inline
      for (let i = 0; i < 6; i += 1) {
        await new Promise((resolve) => window.setTimeout(resolve, 1500))
        if (!openRef.current) return
        const list = await api.accounts()
        if (!openRef.current) return
        const fresh = list.find((a) => a.id === createdAccount.id)
        if (fresh && fresh.health !== 'unknown') {
          setCreatedAccount(fresh)
          await queryClient.invalidateQueries({ queryKey: ['accounts'] })
          if (!openRef.current) return
          const ok = ['up', 'healthy', 'connected', 'ok'].includes(fresh.health.toLowerCase())
          setTestState(ok ? 'connected' : 'failed')
          setTestDetail(
            fresh.health_detail ||
              (ok ? 'Account responded and is ready to route requests.' : `Health reported: ${fresh.health}`),
          )
          return
        }
      }
      await queryClient.invalidateQueries({ queryKey: ['accounts'] })
    } catch (err) {
      setTestState('failed')
      setTestDetail(err instanceof Error ? err.message : 'Connection test failed.')
      toast.error('Connection test failed')
    }
  }

  async function copyText(value: string, which: 'code' | 'url') {
    try {
      await navigator.clipboard.writeText(value)
      if (which === 'code') {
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

  const { engines: registryEngines } = useEngineRegistry()
  const primaryProviders = [...registryEngines]
    .filter((e) => e.kind === 'agent')
    .sort((a, b) => (AGENT_ORDER.get(a.name) ?? 99) - (AGENT_ORDER.get(b.name) ?? 99))
    .map(providerFromDescriptor)
  const modelProviders = registryEngines
    .filter((e) => e.kind === 'model')
    .map(providerFromDescriptor)
  const allProviders = [...primaryProviders, ...modelProviders]
  const currentDescriptor = registryEngines.find((e) => e.name === engine)
  const currentProvider = allProviders.find((p) => p.engine === engine) ?? allProviders[0]
  const countdown = formatCountdown(deadlineMs, nowMs)
  const loginFailed = session?.status === 'failed' || session?.status === 'expired'

  const sheetTitle = done
    ? 'Account connected'
    : step === 1
      ? 'Connect an account'
      : step === 2
        ? `Configure ${engineLabel(engine, registryEngines)}`
        : `Sign in to ${engineLabel(engine, registryEngines)}`

  const sheetDescription = done
    ? 'Your account is saved and ready to use in routing profiles.'
    : step === 1
      ? 'Choose a provider to link with this gateway.'
      : step === 2
        ? 'Name this identity and set how many tasks may run at once.'
        : authMethod === 'subscription'
          ? 'Complete the provider sign-in below.'
          : 'Enter your API credentials below.'

  const footer = done ? (
    <>
      <Button
        variant="secondary"
        loading={testState === 'testing'}
        onClick={() => void handleRunTest()}
      >
        Run a test
      </Button>
      <Button
        variant="primary"
        onClick={() => {
          resetWizard()
          onOpenChange(false)
        }}
      >
        Done
      </Button>
    </>
  ) : step === 1 ? (
    <Button variant="ghost" onClick={() => void handleCancelAndClose()}>
      Cancel
    </Button>
  ) : step === 2 ? (
    <>
      <Button variant="ghost" disabled={busy} onClick={() => void handleCancelAndClose()}>
        Cancel
      </Button>
      <Button type="submit" form="connect-account-details-form" variant="primary" loading={busy}>
        Continue
      </Button>
    </>
  ) : authMethod === 'subscription' ? (
    <>
      <Button variant="ghost" disabled={busy} onClick={() => void handleCancelAndClose()}>
        Cancel sign-in
      </Button>
      {loginFailed && (
        <Button variant="primary" loading={busy} onClick={() => void handleRetryLogin()}>
          Try again
        </Button>
      )}
    </>
  ) : (
    <>
      <Button variant="ghost" disabled={busy} onClick={() => void handleCancelAndClose()}>
        Cancel
      </Button>
      <Button type="submit" form="connect-account-key-form" variant="primary" loading={busy}>
        Save &amp; connect
      </Button>
    </>
  )

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          void handleCancelAndClose()
        }
      }}
      title={sheetTitle}
      description={sheetDescription}
      wide
      footer={footer}
    >
      {!done && (
        <div className="g-wizard-steps" aria-label="Setup steps">
          <span
            className={`g-wizard-step-dot${step === 1 ? ' is-active' : step > 1 ? ' is-done' : ''}`}
          >
            1. Provider
          </span>
          <span
            className={`g-wizard-step-dot${step === 2 ? ' is-active' : step > 2 ? ' is-done' : ''}`}
          >
            2. Details
          </span>
          <span className={`g-wizard-step-dot${step === 3 ? ' is-active' : ''}`}>
            3. Sign in
          </span>
        </div>
      )}

      {error && (
        <div style={{ marginBottom: 'var(--space-4)' }}>
          <ErrorCard
            title="Something went wrong"
            error={error}
            onRetry={() => {
              if (busy) return
              if (step === 2) {
                void startSubscriptionLogin()
              } else if (step === 3 && authMethod === 'subscription' && createdAccount) {
                void handleRetryLogin()
              } else if (step === 3 && authMethod === 'api_key') {
                void submitApiKey()
              } else {
                setError(null)
              }
            }}
          />
        </div>
      )}

      {done ? (
        <div className="g-success-panel">
          <div className="g-success-check" aria-hidden="true">
            <svg width="30" height="30" viewBox="0 0 24 24" fill="none">
              <motion.circle
                cx="12"
                cy="12"
                r="10"
                stroke="currentColor"
                strokeWidth="2"
                initial={reducedMotion ? { pathLength: 1 } : { pathLength: 0 }}
                animate={{ pathLength: 1 }}
                transition={{ duration: 0.3, ease: 'easeOut' }}
              />
              <motion.path
                d="M8 12.5l2.7 2.7L16.5 9.5"
                stroke="currentColor"
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
                initial={reducedMotion ? { pathLength: 1 } : { pathLength: 0 }}
                animate={{ pathLength: 1 }}
                transition={{ duration: 0.25, delay: 0.15, ease: 'easeOut' }}
              />
            </svg>
          </div>
          <div className="g-stack-sm" style={{ alignItems: 'center' }}>
            <h3 className="g-card-title">{createdAccount?.name ?? name}</h3>
            <div className="g-row-wrap" style={{ justifyContent: 'center' }}>
              <ProviderMark engine={createdAccount?.engine ?? engine} size="sm" />
              <span className="g-muted">
                {engineLabel(createdAccount?.engine ?? engine)} ·{' '}
                {authMethodLabel(createdAccount?.auth_method ?? authMethod)}
              </span>
            </div>
          </div>

          {testState !== 'idle' && (
            <div
              className={`g-notice-box${
                testState === 'connected'
                  ? ' is-success'
                  : testState === 'failed'
                    ? ' is-warn'
                    : ''
              }`}
              role="status"
              style={{ width: '100%', textAlign: 'left', alignItems: 'center' }}
            >
              {testState === 'testing' || testState === 'queued' ? (
                <ThinkingOrb state="connecting" size={20} aria-hidden="true" />
              ) : (
                <StatusPill status={createdAccount?.health ?? (testState === 'connected' ? 'connected' : 'down')} />
              )}
              <span>{testDetail ?? 'Running health check…'}</span>
            </div>
          )}
        </div>
      ) : step === 1 ? (
        <div className="g-stack">
          <div className="g-provider-tiles">
            {primaryProviders.map((provider) => (
              <button
                key={provider.engine}
                type="button"
                className={`g-provider-tile${engine === provider.engine ? ' is-selected' : ''}`}
                onClick={() => selectProvider(provider)}
              >
                <ProviderMark engine={provider.engine} size="lg" showTitle={false} />
                <div className="g-provider-tile-body">
                  <span className="g-provider-tile-title">
                    <span>{engineLabel(provider.engine, registryEngines)}</span>
                    {provider.badge && <Badge size="sm">{provider.badge}</Badge>}
                  </span>
                  <span className="g-provider-tile-desc">{provider.signInNote}</span>
                </div>
                <ChevronRight size={16} color="var(--text-3)" aria-hidden="true" />
              </button>
            ))}
          </div>

          <div className="g-stack-sm">
            <button
              type="button"
              className="g-collapse-toggle"
              aria-expanded={apiProvidersOpen}
              onClick={() => setApiProvidersOpen((prev) => !prev)}
            >
              <span className="g-row-wrap">
                <KeyRound size={15} aria-hidden="true" />
                <span>API key &amp; model providers</span>
                <Badge size="sm">{modelProviders.length}</Badge>
              </span>
              {apiProvidersOpen ? (
                <ChevronDown size={15} aria-hidden="true" />
              ) : (
                <ChevronRight size={15} aria-hidden="true" />
              )}
            </button>

            {apiProvidersOpen && (
              <div className="g-provider-tiles">
                {modelProviders.map((provider) => (
                  <button
                    key={provider.engine}
                    type="button"
                    className={`g-provider-tile${engine === provider.engine ? ' is-selected' : ''}`}
                    onClick={() => selectProvider(provider)}
                  >
                    <ProviderMark engine={provider.engine} size="lg" showTitle={false} />
                    <div className="g-provider-tile-body">
                      <span className="g-provider-tile-title">
                        <span>{engineLabel(provider.engine, registryEngines)}</span>
                        {provider.badge && <Badge size="sm">{provider.badge}</Badge>}
                      </span>
                      <span className="g-provider-tile-desc">{provider.signInNote}</span>
                    </div>
                    <ChevronRight size={16} color="var(--text-3)" aria-hidden="true" />
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>
      ) : step === 2 ? (
        <form
          id="connect-account-details-form"
          className="g-stack"
          onSubmit={(e) => void handleDetailsSubmit(e)}
        >
          <div className="g-row-between">
            <div className="g-row-wrap">
              <ProviderMark engine={engine} size="md" showTitle={false} />
              <div>
                <div style={{ fontWeight: 600, fontSize: 'var(--text-sm)' }}>
                  {engineLabel(engine)}
                </div>
                <div className="g-hint-sm">{currentProvider.signInNote}</div>
              </div>
            </div>
            <Button
              variant="ghost"
              size="sm"
              icon={<ArrowLeft size={14} />}
              onClick={() => {
                setError(null)
                setStep(1)
              }}
            >
              Change
            </Button>
          </div>

          <Field label="Account name" htmlFor="connect-account-name" required>
            <TextInput
              id="connect-account-name"
              required
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={`e.g. Personal ${engineLabel(engine)}`}
            />
          </Field>

          {(engine === 'codex' || engine === 'claude_code') && (
            <div className="g-field">
              <span className="g-field-label">Sign-in method</span>
              <SegmentedControl<'subscription' | 'api_key'>
                ariaLabel="Sign-in method"
                value={authMethod === 'subscription' ? 'subscription' : 'api_key'}
                onChange={setAuthMethod}
                options={[
                  { value: 'subscription', label: 'Official sign-in' },
                  { value: 'api_key', label: 'API key' },
                ]}
              />
              {authMethod === 'api_key' && (
                <span className="g-field-hint">
                  Decrypted key is passed inside the task container as{' '}
                  <code>{cliApiKeyEnvHint(engine)}</code> (override with{' '}
                  <code>config.api_key_env</code>).
                </span>
              )}
            </div>
          )}

          {engine === 'custom' && (
            <>
              <div className="g-field">
                <span className="g-field-label">Authentication method</span>
                <SegmentedControl<'api_key' | 'none' | 'subscription'>
                  ariaLabel="Authentication method"
                  value={
                    authMethod === 'none'
                      ? 'none'
                      : authMethod === 'subscription'
                        ? 'subscription'
                        : 'api_key'
                  }
                  onChange={(next) => {
                    setAuthMethod(next)
                    setCustomConfigText(customEngineTemplate(next))
                  }}
                  options={[
                    { value: 'api_key', label: 'API key' },
                    { value: 'none', label: 'No authentication' },
                    { value: 'subscription', label: 'CLI sign-in' },
                  ]}
                />
              </div>

              <SchemaConfigEditor
                schema={currentDescriptor?.config_schema}
                value={customConfigText}
                onChange={setCustomConfigText}
                textareaId="connect-account-custom-config"
                jsonLabel="Configuration (JSON)"
                templateAction={
                  <button
                    type="button"
                    className="g-inline-link"
                    style={{
                      border: 0,
                      background: 'transparent',
                      padding: 0,
                      fontSize: 'var(--text-xs)',
                      cursor: 'pointer',
                    }}
                    onClick={() => setCustomConfigText(customEngineTemplate(authMethod))}
                  >
                    Load template
                  </button>
                }
                hint={
                  <>
                    {CUSTOM_ENGINE_FIELDS_HINT}{' '}
                    <a
                      href={CUSTOM_ENGINE_DOC_URL}
                      target="_blank"
                      rel="noreferrer"
                      className="g-inline-link"
                    >
                      CUSTOM-ENGINES.md
                    </a>
                  </>
                }
              />
            </>
          )}

          {(engine === 'ollama' || engine === 'openai_compatible') && (
            <Field
              label="Endpoint URL"
              htmlFor="connect-account-url"
              hint="Optional custom base URL for this provider."
            >
              <TextInput
                id="connect-account-url"
                type="url"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
                placeholder={
                  engine === 'ollama' ? 'http://localhost:11434' : 'https://api.example.com/v1'
                }
              />
            </Field>
          )}

          {isModelEngine(engine, registryEngines) && (
            <Field
              label="Extra headers (JSON)"
              htmlFor="connect-account-extra-headers"
              hint="Optional HTTP headers forwarded to Bifrost and direct media calls (sensitive auth headers are rejected)."
            >
              <textarea
                id="connect-account-extra-headers"
                className="g-textarea g-mono"
                rows={3}
                value={extraHeadersText}
                onChange={(e) => setExtraHeadersText(e.target.value)}
                placeholder={'{\n  "HTTP-Referer": "https://app.example.com"\n}'}
              />
            </Field>
          )}

          <div className="g-two-col">
            <Field label="Group" htmlFor="connect-account-group" hint="Optional label for organizing accounts.">
              <TextInput
                id="connect-account-group"
                value={group}
                onChange={(e) => setGroup(e.target.value)}
                placeholder="e.g. development"
              />
            </Field>

            <Field
              label="Concurrency"
              htmlFor="connect-account-concurrency"
              hint="How many tasks may run at once."
            >
              <TextInput
                id="connect-account-concurrency"
                type="number"
                min={1}
                max={100}
                value={concurrency}
                onChange={(e) => setConcurrency(e.target.value)}
              />
            </Field>
          </div>

          <div className="g-notice-box">
            <ShieldCheck size={16} style={{ flexShrink: 0, marginTop: 1 }} aria-hidden="true" />
            <span>
              Use accounts you own or applications you operate. Each account keeps isolated
              credentials and concurrency limits.
            </span>
          </div>
        </form>
      ) : authMethod === 'subscription' ? (
        <div className="g-stack">
          <div className="g-waiting-banner" role="status">
            <div className="g-waiting-banner-left">
              {!loginFailed && <ThinkingOrb state="connecting" size={20} aria-hidden="true" />}
              <span>
                {loginFailed
                  ? session?.status === 'expired'
                    ? 'Sign-in code expired. Start a new session to try again.'
                    : 'Sign-in failed. Try starting a new session.'
                  : engine === 'codex'
                    ? 'Waiting for you to approve…'
                    : codeSubmitted
                      ? 'Code submitted. Waiting for sign-in to complete…'
                      : 'Waiting for you to complete sign-in…'}
              </span>
            </div>
            {engine === 'codex' && !loginFailed && (
              <span className="g-countdown" aria-label="Time remaining">
                {countdown.expired ? 'Expired' : `${countdown.text} left`}
              </span>
            )}
          </div>

          {session?.verification_url && (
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
                    {engine === 'claude_code' ? 'Open claude.ai sign-in' : 'Open Codex sign-in'}
                  </span>
                </a>
                <Button
                  variant="ghost"
                  size="md"
                  icon={copiedUrl ? <Check size={14} /> : <Copy size={14} />}
                  onClick={() => void copyText(session.verification_url!, 'url')}
                >
                  {copiedUrl ? 'Copied link' : 'Copy link'}
                </Button>
              </div>
            </div>
          )}

          {session?.user_code && (
            <div className="g-device-code-box">
              <span className="g-field-label">2. Enter this device code</span>
              <code className="g-device-code-value">{session.user_code}</code>
              <Button
                variant="secondary"
                size="sm"
                icon={copiedCode ? <Check size={14} /> : <Copy size={14} />}
                onClick={() => void copyText(session.user_code!, 'code')}
              >
                {copiedCode ? 'Copied code' : 'Copy code'}
              </Button>
            </div>
          )}

          {engine === 'codex' && !session?.user_code && !session?.verification_url && !loginFailed && (
            <div className="g-notice-box">
              <LoaderCircle size={15} className="g-spin" aria-hidden="true" />
              <span>Preparing your one-time sign-in link and device code…</span>
            </div>
          )}

          {(engine === 'claude_code' || engine === 'custom') && (
            <form className="g-stack-sm" onSubmit={(e) => void handleSubmitClaudeCode(e)}>
              <Field
                label={engine === 'custom' ? '2. Sign-in response / code' : '2. Authorization code'}
                htmlFor="claude-auth-code"
                hint={
                  engine === 'custom'
                    ? 'If your CLI prompts for a code or confirmation line, paste it below.'
                    : 'Paste the code claude.ai shows after approving.'
                }
              >
                <div className="g-row-wrap">
                  <div style={{ flex: '1 1 240px', minWidth: 0 }}>
                    <TextInput
                      id="claude-auth-code"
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

          {session?.output && (
            <details className="g-log-details">
              <summary>Sign-in output</summary>
              <pre className="g-log-pre">{session.output}</pre>
            </details>
          )}
        </div>
      ) : (
        <form
          id="connect-account-key-form"
          className="g-stack"
          onSubmit={(e) => void handleSubmitApiKey(e)}
        >
          <div className="g-row-between">
            <div className="g-row-wrap">
              <ProviderMark engine={engine} size="md" showTitle={false} />
              <div>
                <div style={{ fontWeight: 600, fontSize: 'var(--text-sm)' }}>{name}</div>
                <div className="g-hint-sm">{engineLabel(engine)} · API key</div>
              </div>
            </div>
            {!createdAccount && (
              <Button
                variant="ghost"
                size="sm"
                icon={<ArrowLeft size={14} />}
                onClick={() => {
                  setError(null)
                  setStep(2)
                }}
              >
                Back
              </Button>
            )}
          </div>

          <Field
            label="API key"
            htmlFor="connect-account-api-key"
            required={engine !== 'ollama'}
            hint={(() => {
              let parsedCfg: Record<string, unknown> | undefined
              if (engine === 'custom') {
                try {
                  parsedCfg = JSON.parse(customConfigText || '{}') as Record<string, unknown>
                } catch {
                  parsedCfg = undefined
                }
              }
              const cliVar = cliApiKeyEnvHint(engine, parsedCfg)
              if (cliVar) {
                return `Injected into the task container as ${cliVar}. Encrypted on the gateway and not shown again.`
              }
              return engine === 'ollama'
                ? 'Optional for local Ollama. Leave blank if your Ollama server does not require a key.'
                : 'Your key is encrypted on the gateway and will not be shown again.'
            })()}
          >
            <TextInput
              id="connect-account-api-key"
              type="password"
              allowReveal
              autoComplete="new-password"
              required={engine !== 'ollama'}
              autoFocus
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder="Paste API key"
              iconLeft={<KeyRound size={15} />}
            />
          </Field>
        </form>
      )}
    </Sheet>
  )
}
