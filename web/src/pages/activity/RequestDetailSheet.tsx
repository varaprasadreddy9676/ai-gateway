import { lazy, Suspense, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { AlertTriangle, Copy, ExternalLink } from 'lucide-react'
import { createApi, type Account, type Application, type RequestRow } from '../../api'
import {
  Badge,
  Button,
  CodeBlock,
  CopyText,
  ErrorCard,
  ProviderMark,
  Sheet,
  SkeletonList,
  StatusPill,
} from '../../components'
import { getAdminToken } from '../../lib/auth'
import { engineLabel } from '../../lib/engines'
import {
  asArray,
  asRecord,
  copyToClipboard,
  extractErrorMessage,
  extractErrorType,
  formatCachedTokens,
  formatCostUsd,
  formatDuration,
  formatExactTime,
  formatRelativeTime,
  formatTokenPair,
  humanizeToken,
} from './format'

const MarkdownAnswer = lazy(() => import('./MarkdownAnswer'))

export interface RequestDetailSheetProps {
  request: RequestRow | null
  onClose: () => void
  apps: Application[]
  accounts: Account[]
}

export function RequestDetailSheet({
  request,
  onClose,
  apps,
  accounts,
}: RequestDetailSheetProps) {
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])

  const detailQuery = useQuery({
    queryKey: ['admin-request-details', request?.id ?? 0],
    queryFn: ({ signal }) => api.requestDetails(request!.id, signal),
    enabled: Boolean(request),
    retry: false,
  })

  const detail = asRecord(detailQuery.data)
  const appRec = asRecord(detail.application)
  const accountRec = asRecord(detail.account)

  const appId =
    typeof appRec.id === 'string' ? appRec.id : request?.application_id ?? undefined
  const appName =
    (typeof appRec.name === 'string' && appRec.name) ||
    (appId ? apps.find((a) => a.id === appId)?.name : undefined) ||
    'Unassigned'

  const accountId =
    typeof accountRec.id === 'string' ? accountRec.id : request?.account_id ?? undefined
  const accountName =
    (typeof accountRec.name === 'string' && accountRec.name) ||
    (accountId ? accounts.find((a) => a.id === accountId)?.name : undefined) ||
    'Unassigned'

  const profile =
    (typeof detail.profile === 'string' && detail.profile) || request?.profile || '—'
  const kind = (typeof detail.kind === 'string' && detail.kind) || request?.kind || 'chat'
  const engine =
    (typeof detail.engine === 'string' && detail.engine) || request?.engine || undefined
  const model =
    (typeof detail.model === 'string' && detail.model) || request?.model || undefined
  const status =
    (typeof detail.status === 'string' && detail.status) || request?.status || 'unknown'
  const startedAt =
    (typeof detail.started_at === 'string' && detail.started_at) || request?.started_at
  const durationMs =
    typeof detail.duration_ms === 'number' ? detail.duration_ms : request?.duration_ms
  const taskId =
    (typeof detail.task_id === 'string' && detail.task_id) || request?.task_id || undefined

  const usageRec = asRecord(detail.usage)
  const inTokens =
    typeof usageRec.input_tokens === 'number'
      ? usageRec.input_tokens
      : request?.input_tokens
  const outTokens =
    typeof usageRec.output_tokens === 'number'
      ? usageRec.output_tokens
      : request?.output_tokens
  const cachedReadTokens =
    typeof usageRec.cached_read_tokens === 'number'
      ? usageRec.cached_read_tokens
      : request?.cached_read_tokens
  const cachedWriteTokens =
    typeof usageRec.cached_write_tokens === 'number'
      ? usageRec.cached_write_tokens
      : request?.cached_write_tokens
  const costUsd =
    typeof usageRec.cost_usd === 'number'
      ? usageRec.cost_usd
      : request?.cost_usd

  const errorVal = detail.error ?? request?.error
  const errorMsg = extractErrorMessage(errorVal)
  const errorType = extractErrorType(errorVal)

  const requestBody = asRecord(detail.request_body)
  const messages = asArray<Record<string, unknown>>(requestBody.messages)
  const hasRequestBody = detail.request_body !== undefined && detail.request_body !== null

  const responseBody = asRecord(detail.response_body)
  const responseText = typeof responseBody.text === 'string' ? responseBody.text : ''
  const hasResponseBody = detail.response_body !== undefined && detail.response_body !== null

  return (
    <Sheet
      open={Boolean(request)}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      wide
      title={
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 'var(--space-2)' }}>
          <span>{profile}</span>
          <StatusPill status={status} />
        </span>
      }
      description={
        request
          ? `${appName} · ${formatRelativeTime(startedAt)} (${formatExactTime(startedAt)})`
          : undefined
      }
      footer={
        taskId ? (
          <Link to="/activity/tasks/$taskId" params={{ taskId }} onClick={onClose}>
            <Button variant="primary" icon={<ExternalLink size={14} />}>
              Open linked task trace
            </Button>
          </Link>
        ) : undefined
      }
    >
      {request && (
        <div className="g-sheet-stack">
          {detailQuery.error && (
            <ErrorCard
              error={detailQuery.error}
              title="Could not load full request trace"
              onRetry={() => void detailQuery.refetch()}
            />
          )}

          <dl className="g-kv-grid">
            <div className="g-kv-item">
              <dt>Application</dt>
              <dd>{appName}</dd>
            </div>
            <div className="g-kv-item">
              <dt>Account</dt>
              <dd style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)' }}>
                {engine && <ProviderMark engine={engine} size="sm" />}
                <span>{accountName}</span>
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Engine &amp; model</dt>
              <dd>
                {engine ? engineLabel(engine) : '—'}
                {model ? <span className="g-mono"> · {model}</span> : null}
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Kind</dt>
              <dd>
                <Badge size="sm" variant="neutral">
                  {humanizeToken(kind)}
                </Badge>
              </dd>
            </div>
            <div className="g-kv-item">
              <dt>Duration</dt>
              <dd className="g-mono">{formatDuration(durationMs)}</dd>
            </div>
            <div className="g-kv-item">
              <dt>Tokens (in / out)</dt>
              <dd className="g-mono">{formatTokenPair(inTokens, outTokens)}</dd>
            </div>
            {(cachedReadTokens !== undefined || cachedWriteTokens !== undefined) && (
              <div className="g-kv-item">
                <dt>Cached (read / write)</dt>
                <dd className="g-mono">
                  {formatCachedTokens(cachedReadTokens, cachedWriteTokens)}
                </dd>
              </div>
            )}
            {costUsd !== undefined && (
              <div className="g-kv-item">
                <dt>Cost</dt>
                <dd className="g-mono">{formatCostUsd(costUsd)}</dd>
              </div>
            )}
            <div className="g-kv-item">
              <dt>Request ID</dt>
              <dd>
                <CopyText value={String(request.id)} label="request ID" />
              </dd>
            </div>
            {taskId && (
              <div className="g-kv-item">
                <dt>Linked task</dt>
                <dd>
                  <CopyText value={taskId} display={taskId.slice(0, 14)} label="task ID" />
                </dd>
              </div>
            )}
          </dl>

          {errorMsg && (
            <div className="g-error-card" role="alert">
              <div className="g-error-card-main">
                <AlertTriangle size={17} className="g-error-card-icon" aria-hidden="true" />
                <div>
                  <p className="g-error-card-title">
                    {errorType ? humanizeToken(errorType) : 'Request failed'}
                  </p>
                  <p className="g-error-card-msg">{errorMsg}</p>
                </div>
              </div>
            </div>
          )}

          {detailQuery.isLoading ? (
            <SkeletonList rows={3} rowHeight={48} />
          ) : (
            <>
              <section className="g-trace-section">
                <div className="g-trace-subhead">
                  <span className="g-trace-subhead-label">Request</span>
                  {hasRequestBody && (
                    <Button
                      size="sm"
                      variant="ghost"
                      icon={<Copy size={13} />}
                      onClick={() =>
                        void copyToClipboard(
                          JSON.stringify(detail.request_body, null, 2),
                          'Request JSON copied',
                        )
                      }
                    >
                      Copy
                    </Button>
                  )}
                </div>

                {messages.length > 0 ? (
                  <div className="g-trace-file-list">
                    {messages.map((msg, idx) => (
                      <div key={idx} className="g-trace-block">
                        <div style={{ marginBottom: 'var(--space-2)' }}>
                          <Badge size="sm" variant="accent">
                            {humanizeToken(
                              typeof msg.role === 'string' ? msg.role : 'message',
                            )}
                          </Badge>
                        </div>
                        {typeof msg.content === 'string'
                          ? msg.content
                          : JSON.stringify(msg.content ?? '', null, 2)}
                      </div>
                    ))}
                  </div>
                ) : hasRequestBody ? (
                  <CodeBlock
                    label="Request payload"
                    code={JSON.stringify(detail.request_body, null, 2)}
                  />
                ) : (
                  <p className="g-field-hint">
                    Request body capture is disabled or unavailable for this record.
                  </p>
                )}
              </section>

              <section className="g-trace-section">
                <div className="g-trace-subhead">
                  <span className="g-trace-subhead-label">Response</span>
                  {responseText && (
                    <Button
                      size="sm"
                      variant="ghost"
                      icon={<Copy size={13} />}
                      onClick={() => void copyToClipboard(responseText, 'Response copied')}
                    >
                      Copy
                    </Button>
                  )}
                </div>

                {responseText ? (
                  <div className="g-trace-block">
                    <Suspense fallback={<SkeletonList rows={2} rowHeight={24} />}>
                      <MarkdownAnswer markdown={responseText} />
                    </Suspense>
                  </div>
                ) : hasResponseBody ? (
                  <CodeBlock
                    label="Response payload"
                    code={JSON.stringify(detail.response_body, null, 2)}
                  />
                ) : (
                  <p className="g-field-hint">
                    Response body capture is disabled or unavailable for this record.
                  </p>
                )}
              </section>

              <details className="g-trace-details">
                <summary>Raw request metadata</summary>
                <div className="g-trace-details-body">
                  <CodeBlock
                    label="Metadata JSON"
                    code={JSON.stringify(
                      {
                        id: request.id,
                        application: appId ? { id: appId, name: appName } : null,
                        profile,
                        kind,
                        engine: engine ?? null,
                        account: accountId ? { id: accountId, name: accountName } : null,
                        model: model ?? null,
                        status,
                        started_at: startedAt ?? null,
                        duration_ms: durationMs ?? null,
                        usage: {
                          input_tokens: inTokens ?? null,
                          output_tokens: outTokens ?? null,
                          cached_read_tokens: cachedReadTokens ?? null,
                          cached_write_tokens: cachedWriteTokens ?? null,
                          ...(costUsd !== undefined ? { cost_usd: costUsd } : {}),
                        },
                      },
                      null,
                      2,
                    )}
                  />
                </div>
              </details>
            </>
          )}
        </div>
      )}
    </Sheet>
  )
}
