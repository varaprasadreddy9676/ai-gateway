import { useEffect, useRef, useState, type FormEvent } from 'react'
import { KeyRound, LogIn, ShieldCheck } from 'lucide-react'
import { ApiError, createApi, setMemoryCSRFToken, type AuthConfig, type AuthMe } from '../api'
import { Banner, Button, Card, Field, TextInput } from '../components'
import { clearAdminToken, setAdminToken } from '../lib/auth'

export interface AdminGateProps {
  notice?: string
  authConfig?: AuthConfig
  inline?: boolean
  onAuthenticated: (token: string, identity?: AuthMe) => void
}

function formatCallbackError(code: string): string | undefined {
  switch (code) {
    case 'forbidden':
      return 'Your SSO account is not mapped to an authorized gateway role.'
    case 'invalid_state':
      return 'Your SSO sign-in request expired or was already used. Please try again.'
    case 'access_denied':
      return 'Sign in was cancelled at the identity provider.'
    case 'oidc_failed':
      return 'Single sign-on callback verification failed. Try again or contact an administrator.'
    default:
      return code ? `Sign-in failed (${code}).` : undefined
  }
}

function formatAuthError(error: unknown): Error {
  if (error instanceof ApiError) {
    if (error.type === 'break_glass_disabled') {
      return new Error('Break-glass admin token authentication is disabled on this gateway.')
    }
    if (error.status === 401 || error.status === 403) {
      return new Error("That token didn't work. Check deploy/compose/secrets/admin-token.")
    }
    if (error.status === 0) {
      return new Error(
        'Could not reach the gateway to verify credentials. Make sure the gateway server is running.',
      )
    }
    return new Error(error.message)
  }
  return error instanceof Error ? error : new Error('Could not verify credentials.')
}

export function AdminGate({ notice, authConfig, inline = false, onAuthenticated }: AdminGateProps) {
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<Error | null>(null)
  const [cfg, setCfg] = useState<AuthConfig>(
    authConfig ?? { oidc_enabled: false, break_glass_enabled: true },
  )
  const [showBreakGlass, setShowBreakGlass] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (authConfig) {
      setCfg(authConfig)
      return
    }
    const ctrl = new AbortController()
    createApi('')
      .authConfig(ctrl.signal)
      .then((res) => setCfg(res))
      .catch(() => undefined)
    return () => ctrl.abort()
  }, [authConfig])

  const urlError =
    typeof window !== 'undefined'
      ? formatCallbackError(new URLSearchParams(window.location.search).get('error') || '')
      : undefined

  function focusInput() {
    queueMicrotask(() => {
      inputRef.current?.focus()
    })
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const trimmed = token.trim()
    if (!trimmed) {
      setError(new Error('Paste your admin token'))
      focusInput()
      return
    }

    setBusy(true)
    setError(null)
    try {
      try {
        const identity = await createApi('').loginWithToken(trimmed)
        clearAdminToken()
        if (identity.csrf_token) setMemoryCSRFToken(identity.csrf_token)
        onAuthenticated('', identity)
        return
      } catch (loginErr) {
        if (!(loginErr instanceof ApiError) || (loginErr.status !== 404 && loginErr.status !== 405)) {
          throw loginErr
        }
      }
      await createApi(trimmed).system()
      setAdminToken(trimmed)
      onAuthenticated(trimmed)
    } catch (err) {
      setError(formatAuthError(err))
      focusInput()
    } finally {
      setBusy(false)
    }
  }

  const returnTo =
    typeof window !== 'undefined' && window.location.pathname.startsWith('/console') && window.location.pathname !== '/console/login'
      ? `${window.location.pathname}${window.location.search}`
      : '/console/'

  const showSSO = cfg.oidc_enabled
  const showTokenForm = cfg.break_glass_enabled && (!showSSO || showBreakGlass)

  const content = (
    <Card variant="plain" className={inline ? undefined : 'g-gate-card'}>
      <div className="g-gate-brand">
        <div className="g-brand-mark" aria-hidden="true">
          g
        </div>
        <div>
          <h1 className="g-card-title">Sign in to Gateway Console</h1>
          <p className="g-card-desc">
            {showSSO
              ? 'Authenticate with single sign-on or break-glass recovery credentials.'
              : 'Verify your admin token to manage accounts, apps, and routing.'}
          </p>
        </div>
      </div>

      {urlError && !error && (
        <Banner tone="warning" art={null} dismissible={false} title="Sign-in failed" description={urlError} />
      )}

      {notice && !error && !urlError && (
        <Banner tone="warning" art={null} dismissible={false} title="Session expired" description={notice} />
      )}

      {showSSO && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-3)' }}>
          <Button
            type="button"
            variant="primary"
            size="lg"
            fullWidth
            icon={<LogIn size={16} />}
            onClick={() => {
              window.location.assign(`/admin/v1/auth/login?return_to=${encodeURIComponent(returnTo)}`)
            }}
          >
            Sign in with SSO
          </Button>
          {cfg.break_glass_enabled && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => setShowBreakGlass((prev) => !prev)}
            >
              {showBreakGlass ? 'Hide break-glass admin token' : 'Use break-glass admin token'}
            </Button>
          )}
        </div>
      )}

      {showTokenForm && (
        <form className="g-gate-form" noValidate onSubmit={(e) => void handleSubmit(e)}>
          <Field
            label={showSSO ? 'Break-glass admin token' : 'Admin token'}
            htmlFor="admin-gate-token"
            required
            error={error?.message}
            hint={
              showSSO
                ? 'Break-glass access grants full admin role and is recorded with auth_method=token.'
                : 'Verified via POST /admin/v1/auth/token with an HttpOnly session cookie.'
            }
          >
            <TextInput
              ref={inputRef}
              id="admin-gate-token"
              type="password"
              allowReveal
              autoComplete="off"
              autoFocus={!showSSO}
              value={token}
              onChange={(e) => {
                setToken(e.target.value)
                if (error) setError(null)
              }}
              placeholder="Paste admin token"
              iconLeft={<KeyRound size={15} />}
              invalid={Boolean(error)}
            />
          </Field>

          <Button
            type="submit"
            variant={showSSO ? 'secondary' : 'primary'}
            size="lg"
            fullWidth
            loading={busy}
            icon={<ShieldCheck size={16} />}
          >
            {busy ? 'Verifying token…' : 'Continue'}
          </Button>
        </form>
      )}

      {!showSSO && !cfg.break_glass_enabled && (
        <Banner
          tone="warning"
          art={null}
          dismissible={false}
          title="No sign-in method enabled"
          description="Neither OIDC/SSO nor break-glass token auth is enabled in this gateway configuration."
        />
      )}

      {cfg.break_glass_enabled && (
        <div className="g-gate-note">
          Break-glass token location: <code className="g-mono">deploy/compose/secrets/admin-token</code>{' '}
          (or configured <code className="g-mono">GW_ADMIN_TOKEN_FILE</code>).
        </div>
      )}
    </Card>
  )

  if (inline) return content
  return <div className="g-gate">{content}</div>
}
