import { Link } from '@tanstack/react-router'
import { Check, ChevronRight } from 'lucide-react'
import { Button, Card, StatusPill } from '../../components'

export interface SetupChecklistProps {
  hasConnectedAccount: boolean
  hasApp: boolean
  hasProfile: boolean
  hasRequest: boolean
  accountsCount?: number
  appsCount?: number
  profilesCount?: number
  onOpenConnectAccount: () => void
}

interface StepItem {
  id: string
  number: number
  title: string
  description: string
  done: boolean
  doneDetail?: string
  ctaLabel: string
  doneCtaLabel: string
  to?: string
  onClick?: () => void
}

export function SetupChecklist({
  hasConnectedAccount,
  hasApp,
  hasProfile,
  hasRequest,
  accountsCount = 0,
  appsCount = 0,
  profilesCount = 0,
  onOpenConnectAccount,
}: SetupChecklistProps) {
  const steps: StepItem[] = [
    {
      id: 'account',
      number: 1,
      title: 'Connect an account',
      description:
        'Link a Codex, Claude Code, Antigravity, or API key account so the gateway can run requests.',
      done: hasConnectedAccount,
      doneDetail:
        accountsCount > 0
          ? `${accountsCount} ${accountsCount === 1 ? 'account' : 'accounts'} configured`
          : undefined,
      ctaLabel: 'Connect account',
      doneCtaLabel: 'Manage accounts',
      onClick: onOpenConnectAccount,
      to: '/accounts',
    },
    {
      id: 'app',
      number: 2,
      title: 'Create an app',
      description:
        'Create an application identity and issue an API key to authorize client requests.',
      done: hasApp,
      doneDetail:
        appsCount > 0 ? `${appsCount} ${appsCount === 1 ? 'app' : 'apps'} created` : undefined,
      ctaLabel: 'Create app',
      doneCtaLabel: 'Manage apps',
      to: '/apps',
    },
    {
      id: 'profile',
      number: 3,
      title: 'Make a profile',
      description:
        'Set up a named route with ordered model or agent targets and automatic fallbacks.',
      done: hasProfile,
      doneDetail:
        profilesCount > 0
          ? `${profilesCount} ${profilesCount === 1 ? 'profile' : 'profiles'} ready`
          : undefined,
      ctaLabel: 'Make a profile',
      doneCtaLabel: 'Manage profiles',
      to: '/profiles',
    },
    {
      id: 'request',
      number: 4,
      title: 'Send your first request',
      description:
        'Run a prompt in the playground to verify authorization, routing, and live responses.',
      done: hasRequest,
      doneDetail: hasRequest ? 'Traffic recorded' : undefined,
      ctaLabel: 'Send a request',
      doneCtaLabel: 'Open playground',
      to: '/playground',
    },
  ]

  const completedCount = steps.filter((s) => s.done).length
  const totalCount = steps.length
  const firstIncompleteIdx = steps.findIndex((s) => !s.done)

  const radius = 29
  const circumference = 2 * Math.PI * radius
  const dashOffset = circumference * (1 - completedCount / totalCount)

  return (
    <div className="g-stack">
      <Card variant="hero-gradient">
        <div className="g-setup-hero">
          <div className="g-setup-hero-copy">
            <span className="g-setup-eyebrow">Get started</span>
            <h2 className="g-setup-heading">
              {completedCount === totalCount
                ? 'Your gateway is ready for traffic'
                : 'Four steps to your first routed request'}
            </h2>
            <p className="g-muted" style={{ margin: 0 }}>
              {completedCount === totalCount
                ? 'All setup steps are complete. You can revisit any configuration area below.'
                : 'Connect a provider account, create an app key, define a profile, and send a test prompt.'}
            </p>
          </div>

          <div className="g-progress-ring-wrap">
            <div
              className="g-progress-ring"
              role="progressbar"
              aria-label="Setup progress"
              aria-valuemin={0}
              aria-valuemax={totalCount}
              aria-valuenow={completedCount}
            >
              <svg width="72" height="72" viewBox="0 0 72 72" aria-hidden="true">
                <circle
                  className="g-progress-ring-track"
                  cx="36"
                  cy="36"
                  r={radius}
                  fill="none"
                  strokeWidth="6"
                />
                <circle
                  className={`g-progress-ring-fill${completedCount === totalCount ? ' is-complete' : ''}`}
                  cx="36"
                  cy="36"
                  r={radius}
                  fill="none"
                  strokeWidth="6"
                  strokeLinecap="round"
                  strokeDasharray={circumference}
                  strokeDashoffset={dashOffset}
                />
              </svg>
              <span className="g-progress-ring-label">
                {completedCount}/{totalCount}
              </span>
            </div>
            <div>
              <div style={{ fontWeight: 600, fontSize: 'var(--text-sm)' }}>
                {completedCount} of {totalCount} complete
              </div>
              <div className="g-hint-sm">
                {completedCount === totalCount
                  ? 'Ready to go'
                  : `Next: ${steps[firstIncompleteIdx]?.title}`}
              </div>
            </div>
          </div>
        </div>
      </Card>

      <div className="g-checklist-grid">
        {steps.map((step, index) => {
          const isNext = index === firstIncompleteIdx
          const variant = isNext ? 'primary' : step.done ? 'ghost' : 'secondary'
          const label = step.done ? step.doneCtaLabel : step.ctaLabel

          return (
            <Card
              key={step.id}
              className={`g-step-card${step.done ? ' is-done' : isNext ? ' is-next' : ''}`}
            >
              <div className="g-step-head">
                <span
                  className={`g-step-badge${step.done ? ' is-done' : isNext ? ' is-next' : ''}`}
                  aria-hidden="true"
                >
                  {step.done ? <Check size={15} /> : step.number}
                </span>
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className="g-row-between" style={{ gap: 'var(--space-2)' }}>
                    <h3 className="g-step-title">{step.title}</h3>
                    <StatusPill
                      status={step.done ? 'connected' : isNext ? 'queued' : 'unknown'}
                      label={step.done ? 'Done' : isNext ? 'Next' : 'Pending'}
                    />
                  </div>
                  <p className="g-step-desc">{step.description}</p>
                </div>
              </div>

              <div className="g-step-foot">
                <span className="g-hint-sm">
                  {step.done ? (step.doneDetail ?? 'Completed') : `Step ${step.number} of ${totalCount}`}
                </span>
                {!step.done && step.onClick ? (
                  <Button
                    variant={variant}
                    size="sm"
                    iconRight={<ChevronRight size={14} />}
                    onClick={step.onClick}
                  >
                    {label}
                  </Button>
                ) : (
                  <Link to={(step.to ?? '/') as never}>
                    <Button variant={variant} size="sm" iconRight={<ChevronRight size={14} />}>
                      {label}
                    </Button>
                  </Link>
                )}
              </div>
            </Card>
          )
        })}
      </div>
    </div>
  )
}
