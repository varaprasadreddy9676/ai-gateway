import { ShieldCheck } from 'lucide-react'
import { Link } from '@tanstack/react-router'
import type { AuditEntry } from '../../api'
import { Badge, Button, CodeBlock, CopyText, Sheet, StatusPill } from '../../components'
import { formatDateTime, formatRelativeTime } from './shared'

export interface AuditDetailSheetProps {
  entry: AuditEntry | null
  onClose: () => void
  humanizeAction: (action: string) => string
}

function prettyJson(val: unknown): string {
  if (val === undefined || val === null) return ''
  try {
    return JSON.stringify(val, null, 2)
  } catch {
    return String(val)
  }
}

export function AuditDetailSheet({ entry, onClose, humanizeAction }: AuditDetailSheetProps) {
  const beforeStr = entry ? prettyJson(entry.before) : ''
  const afterStr = entry ? prettyJson(entry.after) : ''

  return (
    <Sheet
      open={Boolean(entry)}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      wide
      title={
        entry ? (
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 'var(--space-2)' }}>
            <span>{humanizeAction(entry.action)}</span>
            <StatusPill
              status={entry.status === 'success' ? 'up' : 'danger'}
              label={entry.status}
            />
          </span>
        ) : undefined
      }
      description={
        entry
          ? `${formatDateTime(entry.at)} (${formatRelativeTime(entry.at, '')})`
          : undefined
      }
      footer={
        entry?.request_id ? (
          <Link
            to="/system"
            search={{ tab: 'logs' }}
            onClick={() => {
              window.sessionStorage.setItem('gw.logs.requestFilter', entry.request_id)
              onClose()
            }}
          >
            <Button variant="secondary" size="sm">
              Open System Logs
            </Button>
          </Link>
        ) : undefined
      }
    >
      {entry && (
        <div className="g-stack">
          <div className="g-notice-inline is-info">
            <span className="g-notice-lead">
              <ShieldCheck size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
              <span>
                Allowlist-redacted snapshot. Credentials, API keys, admin tokens, and webhook signing
                secrets are never written to <code>admin_audit</code>.
              </span>
            </span>
          </div>

          <p className="g-text-sm" style={{ margin: 0, fontWeight: 500 }}>
            {entry.summary}
          </p>

          <dl className="g-kv-grid">
            <div className="g-kv-item">
              <dt>Actor</dt>
              <dd>
                <Badge size="sm" variant="neutral">
                  {entry.actor}
                </Badge>
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Action</dt>
              <dd>
                <code className="g-mono">{entry.action}</code>
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Resource</dt>
              <dd>
                <span className="g-mono">
                  {entry.resource_type}
                  {entry.resource_id ? ` · ${entry.resource_id}` : ''}
                </span>
              </dd>
            </div>
            {entry.app_id && (
              <div className="g-kv-item">
                <dt>Application ID</dt>
                <dd>
                  <CopyText value={entry.app_id} label="application ID" />
                </dd>
              </div>
            )}
            <div className="g-kv-item">
              <dt>Request ID</dt>
              <dd>
                <CopyText value={entry.request_id} label="request ID" />
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Client IP</dt>
              <dd className="g-mono">{entry.ip || '—'}</dd>
            </div>
            {entry.user_agent && (
              <div className="g-kv-item" style={{ gridColumn: '1 / -1' }}>
                <dt>User-Agent</dt>
                <dd className="g-hint-sm" style={{ wordBreak: 'break-word' }}>
                  {entry.user_agent}
                </dd>
              </div>
            )}
            {entry.error_type && (
              <div className="g-kv-item">
                <dt>Error type</dt>
                <dd>
                  <Badge size="sm" variant="danger">
                    {entry.error_type}
                  </Badge>
                </dd>
              </div>
            )}
          </dl>

          <div className="g-two-col">
            <div className="g-stack-sm">
              <span className="g-detail-label">Before</span>
              {beforeStr ? (
                <CodeBlock label="Before JSON" code={beforeStr} />
              ) : (
                <p className="g-field-hint">None (created or not recorded).</p>
              )}
            </div>
            <div className="g-stack-sm">
              <span className="g-detail-label">After</span>
              {afterStr ? (
                <CodeBlock label="After JSON" code={afterStr} />
              ) : (
                <p className="g-field-hint">None (deleted or failure).</p>
              )}
            </div>
          </div>
        </div>
      )}
    </Sheet>
  )
}
