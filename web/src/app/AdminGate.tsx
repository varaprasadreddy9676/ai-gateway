import { useState, type FormEvent } from 'react'
import { KeyRound, ShieldCheck } from 'lucide-react'
import { ApiError, createApi } from '../api'
import { Button, Card, ErrorCard, Field, TextInput } from '../components'
import { setAdminToken } from '../lib/auth'

export interface AdminGateProps {
  notice?: string
  onAuthenticated: (token: string) => void
}

function formatAuthError(error: unknown): Error {
  if (error instanceof ApiError) {
    if (error.status === 401 || error.status === 403) {
      return new Error(
        'That admin token was not accepted. Check deploy/compose/secrets/admin-token and try again.',
      )
    }
    if (error.status === 0) {
      return new Error(
        'Could not reach the gateway to verify the token. Make sure the gateway server is running.',
      )
    }
    return new Error(error.message)
  }
  return error instanceof Error ? error : new Error('Could not verify the admin token.')
}

export function AdminGate({ notice, onAuthenticated }: AdminGateProps) {
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<Error | null>(null)

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const trimmed = token.trim()
    if (!trimmed) {
      setError(new Error('Paste your admin token before continuing.'))
      return
    }

    setBusy(true)
    setError(null)
    try {
      await createApi(trimmed).system()
      setAdminToken(trimmed)
      onAuthenticated(trimmed)
    } catch (err) {
      setError(formatAuthError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="g-gate">
      <Card variant="hero-gradient" className="g-gate-card">
        <div className="g-gate-brand">
          <div className="g-brand-mark" aria-hidden="true">
            g
          </div>
          <div>
            <h1 className="g-card-title">Sign in to Gateway Console</h1>
            <p className="g-card-desc">Verify your admin token to manage accounts, apps, and routing.</p>
          </div>
        </div>

        {(error || notice) && (
          <ErrorCard
            title={error ? 'Sign-in failed' : 'Session expired'}
            error={error ?? notice}
          />
        )}

        <form className="g-gate-form" onSubmit={(e) => void handleSubmit(e)}>
          <Field
            label="Admin token"
            htmlFor="admin-gate-token"
            required
            hint="Your token is verified against GET /admin/v1/system before opening the console."
          >
            <TextInput
              id="admin-gate-token"
              type="password"
              allowReveal
              autoComplete="off"
              autoFocus
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="Paste admin token"
              iconLeft={<KeyRound size={15} />}
              invalid={Boolean(error)}
            />
          </Field>

          <Button
            type="submit"
            variant="primary"
            size="lg"
            fullWidth
            loading={busy}
            icon={<ShieldCheck size={16} />}
          >
            {busy ? 'Verifying token…' : 'Continue'}
          </Button>
        </form>

        <div className="g-gate-note">
          Find your instance token in <code className="g-mono">deploy/compose/secrets/admin-token</code>{' '}
          (or your configured <code className="g-mono">GW_ADMIN_TOKEN_FILE</code>). It stays in this
          browser only and is sent solely to this gateway&apos;s admin API.
        </div>
      </Card>
    </div>
  )
}
