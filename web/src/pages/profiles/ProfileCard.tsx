import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Clock, Pencil, Play, Shield, Trash2, X } from 'lucide-react'
import type { Account, Profile } from '../../api'
import {
  Badge,
  Button,
  Card,
  ConfirmDialog,
  IconButton,
  ProviderMark,
} from '../../components'
import { engineLabel } from '../../lib/engines'
import { duration } from '../../lib/format'
import { formatPolicySummary } from './policy'

export interface ProfileCardProps {
  profile: Profile
  accounts: Account[]
  onEdit: (profile: Profile) => void
  onDelete: (profile: Profile) => Promise<void>
}

function formatKind(kind: string): { label: string; variant: 'accent' | 'info' | 'neutral' } {
  const lower = kind.toLowerCase()
  if (lower === 'agent') return { label: 'Agent', variant: 'accent' }
  if (lower === 'model' || lower === 'chat') return { label: 'Model', variant: 'info' }
  return { label: kind, variant: 'neutral' }
}

export function ProfileCard({ profile, accounts, onEdit, onDelete }: ProfileCardProps) {
  const [testOpen, setTestOpen] = useState(false)
  const popoverRef = useRef<HTMLDivElement>(null)
  const accountById = new Map(accounts.map((a) => [a.id, a]))
  const kindInfo = formatKind(profile.kind)
  const policySummary = formatPolicySummary(profile.policy)

  useEffect(() => {
    if (!testOpen) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setTestOpen(false)
    }
    const onPointerDown = (e: MouseEvent) => {
      if (!popoverRef.current?.contains(e.target as Node)) {
        setTestOpen(false)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    window.addEventListener('mousedown', onPointerDown)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      window.removeEventListener('mousedown', onPointerDown)
    }
  }, [testOpen])

  return (
    <Card className="g-profile-card">
      <div className="g-profile-card-head">
        <div className="g-profile-card-title">
          <h2 className="g-profile-name">{profile.name}</h2>
          <Badge variant={kindInfo.variant} size="sm">
            {kindInfo.label}
          </Badge>
          {profile.capability && profile.capability !== profile.kind && (
            <Badge size="sm">{profile.capability}</Badge>
          )}
        </div>
        <span
          className="g-toolbar-meta g-mono"
          title={`Timeout: ${profile.timeout_s} seconds`}
        >
          <Clock size={13} aria-hidden="true" />
          {duration(profile.timeout_s * 1000)}
        </span>
      </div>

      <div>
        <span className="g-app-stat-label" style={{ display: 'block', marginBottom: 8 }}>
          Target pipeline ({profile.targets.length})
        </span>
        {profile.targets.length === 0 ? (
          <span className="g-field-hint">No targets configured</span>
        ) : (
          <div className="g-pipeline" aria-label="Target fallback order">
            {profile.targets.map((target, idx) => {
              const pinned = target.account_id ? accountById.get(target.account_id) : undefined
              return (
                <div
                  key={`${target.engine}-${target.model}-${idx}`}
                  style={{ display: 'inline-flex', alignItems: 'center', gap: 'var(--space-2)', maxWidth: '100%' }}
                >
                  {idx > 0 && (
                    <ArrowRight
                      size={14}
                      className="g-pipeline-arrow"
                      aria-hidden="true"
                    />
                  )}
                  <span
                    className="g-pipeline-node"
                    title={`${engineLabel(target.engine)} · ${target.model}${pinned ? ` · ${pinned.name}` : ''}`}
                  >
                    <ProviderMark engine={target.engine} size="sm" />
                    <span className="g-pipeline-node-meta">
                      <span className="g-pipeline-model">{target.model}</span>
                      {target.effort && (
                        <span className="g-pipeline-detail">· {target.effort}</span>
                      )}
                      {target.speed === 'fast' && (
                        <Badge variant="accent" size="sm">
                          Fast
                        </Badge>
                      )}
                      {pinned && (
                        <span className="g-pipeline-detail">· {pinned.name}</span>
                      )}
                    </span>
                  </span>
                </div>
              )
            })}
          </div>
        )}
      </div>

      <div className="g-profile-foot">
        <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
          <span className="g-field-hint">
            {profile.targets.length === 1
              ? 'Single target · no fallback'
              : `1 primary · ${profile.targets.length - 1} ${profile.targets.length - 1 === 1 ? 'fallback' : 'fallbacks'}`}
          </span>
          {policySummary && (
            <Badge size="sm" variant="neutral" title={`Execution policy: ${policySummary}`}>
              <Shield size={11} aria-hidden="true" />
              {policySummary}
            </Badge>
          )}
        </div>

        <div className="g-profile-actions">
          <Button
            size="sm"
            variant="secondary"
            icon={<Pencil size={13} />}
            onClick={() => onEdit(profile)}
            aria-label={`Edit ${profile.name}`}
          >
            Edit
          </Button>

          <div className="g-popover-wrap" ref={popoverRef}>
            <Button
              size="sm"
              variant="secondary"
              icon={<Play size={13} />}
              aria-expanded={testOpen}
              aria-haspopup="dialog"
              onClick={() => setTestOpen((prev) => !prev)}
              aria-label={`Test ${profile.name}`}
            >
              Test
            </Button>

            {testOpen && (
              <div
                className="g-inline-popover"
                role="dialog"
                aria-label={`Test ${profile.name}`}
              >
                <div className="g-inline-popover-head">
                  <strong style={{ fontSize: 'var(--text-sm)' }}>Test {profile.name}</strong>
                  <IconButton
                    aria-label="Close test popover"
                    size="sm"
                    variant="ghost"
                    onClick={() => setTestOpen(false)}
                  >
                    <X size={14} />
                  </IconButton>
                </div>
                <p className="g-field-hint" style={{ color: 'var(--text-2)', lineHeight: 1.5 }}>
                  This gateway has no key-less admin test endpoint — requests always run through an
                  app&apos;s API key and allowed accounts. Open Playground to pick an app and test
                  this profile live.
                </p>
                <Link
                  to="/playground"
                  search={{ profile: profile.name }}
                  onClick={() => setTestOpen(false)}
                >
                  <Button variant="primary" size="sm" fullWidth icon={<Play size={13} />}>
                    Open in Playground
                  </Button>
                </Link>
              </div>
            )}
          </div>

          <ConfirmDialog
            title={`Delete ${profile.name}?`}
            description="Apps calling this profile will no longer be able to route requests until recreated."
            trigger={
              <>
                <Trash2 size={13} aria-hidden="true" />
                Delete
              </>
            }
            triggerVariant="danger"
            triggerSize="sm"
            confirmLabel="Delete profile"
            onConfirm={() => onDelete(profile)}
          />
        </div>
      </div>
    </Card>
  )
}
