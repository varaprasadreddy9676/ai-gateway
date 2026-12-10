import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { AppWindow, ArrowRight, ChevronDown, ChevronUp, Info, Route as RouteIcon, ShieldCheck } from 'lucide-react'

export type FlowGuideStepKey = 'accounts' | 'profiles' | 'apps'

export interface FlowGuideProps {
  /** Which entity page is currently open so that step is highlighted. */
  active: FlowGuideStepKey
  /** Optional counts to show live totals beside each concept. */
  counts?: {
    accounts?: number
    profiles?: number
    apps?: number
  }
}

const STORAGE_KEY = 'gw.flow_guide.collapsed'

function readCollapsed(): boolean {
  if (typeof window === 'undefined') return false
  try {
    return window.localStorage.getItem(STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

export function FlowGuide({ active, counts }: FlowGuideProps) {
  const [collapsed, setCollapsed] = useState<boolean>(readCollapsed)

  function toggleCollapsed() {
    setCollapsed((prev) => {
      const next = !prev
      try {
        window.localStorage.setItem(STORAGE_KEY, next ? '1' : '0')
      } catch {
        // ignore storage errors
      }
      return next
    })
  }

  if (collapsed) {
    return (
      <div className="g-flow-guide is-collapsed" role="region" aria-label="How the gateway works">
        <div className="g-flow-guide-collapsed-row">
          <span className="g-flow-guide-collapsed-text">
            <Info size={14} aria-hidden="true" />
            <span>
              <strong>Mental model:</strong> Client <strong>Apps</strong> authenticate with a{' '}
              <code>gwk_</code> key, ask for a <strong>Profile</strong> name, and run on allowed{' '}
              <strong>Accounts</strong>.
            </span>
          </span>
          <button
            type="button"
            className="g-flow-guide-toggle"
            onClick={toggleCollapsed}
            aria-expanded="false"
          >
            <span>Show guide</span>
            <ChevronDown size={14} aria-hidden="true" />
          </button>
        </div>
      </div>
    )
  }

  const steps: {
    key: FlowGuideStepKey
    to: '/accounts' | '/profiles' | '/apps'
    number: string
    title: string
    summary: string
    count?: number
    icon: ReactNode
  }[] = [
    {
      key: 'accounts',
      to: '/accounts',
      number: '1',
      title: 'Accounts',
      summary: 'Your AI subscriptions & API keys that execute prompts.',
      count: counts?.accounts,
      icon: <ShieldCheck size={15} aria-hidden="true" />,
    },
    {
      key: 'profiles',
      to: '/profiles',
      number: '2',
      title: 'Profiles',
      summary: 'Named routes (like coding-fast) with model targets & fallbacks.',
      count: counts?.profiles,
      icon: <RouteIcon size={15} aria-hidden="true" />,
    },
    {
      key: 'apps',
      to: '/apps',
      number: '3',
      title: 'Apps',
      summary: 'Your calling software: issues gwk_ keys & chooses allowed accounts.',
      count: counts?.apps,
      icon: <AppWindow size={15} aria-hidden="true" />,
    },
  ]

  return (
    <section className="g-flow-guide" aria-label="How Accounts, Profiles, and Apps fit together">
      <div className="g-flow-guide-head">
        <div className="g-flow-guide-heading">
          <Info size={15} aria-hidden="true" />
          <span>How requests flow: App → Profile → Account</span>
        </div>
        <button
          type="button"
          className="g-flow-guide-toggle"
          onClick={toggleCollapsed}
          aria-expanded="true"
        >
          <span>Hide guide</span>
          <ChevronUp size={14} aria-hidden="true" />
        </button>
      </div>

      <div className="g-flow-guide-steps">
        {steps.map((step, idx) => {
          const isCurrent = step.key === active
          return (
            <div key={step.key} className="g-flow-guide-slot">
              <Link
                to={step.to}
                className={`g-flow-step${isCurrent ? ' is-active' : ''}`}
                aria-current={isCurrent ? 'page' : undefined}
              >
                <div className="g-flow-step-top">
                  <span className="g-flow-step-badge">{step.icon}</span>
                  <span className="g-flow-step-title">{step.title}</span>
                  {step.count !== undefined && (
                    <span className="g-flow-step-count">{step.count}</span>
                  )}
                </div>
                <p className="g-flow-step-desc">{step.summary}</p>
              </Link>
              {idx < steps.length - 1 && (
                <span className="g-flow-arrow" aria-hidden="true">
                  <ArrowRight size={14} />
                </span>
              )}
            </div>
          )
        })}
      </div>
    </section>
  )
}
