import { lazy, Suspense, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Activity, ChevronRight, Play } from 'lucide-react'
import type { Account, Api, RequestRow } from '../../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  ProviderMark,
  Sheet,
  SkeletonList,
  StatusPill,
} from '../../components'
import { engineLabel } from '../../lib/engines'
import { absoluteTime, compactNumber, duration, relativeTime } from '../../lib/format'
import { setPreselectedPlaygroundApp } from '../playground/storage'

const MarkdownView = lazy(() => import('../../components/MarkdownView'))

export interface AppActivityTabProps {
  appId: string
  accounts: Account[]
  api: Api
}

export function AppActivityTab({ appId, accounts, api }: AppActivityTabProps) {
  const navigate = useNavigate()
  const [selectedRequest, setSelectedRequest] = useState<RequestRow | null>(null)

  const activityQuery = useQuery({
    queryKey: ['application-activity', appId],
    queryFn: ({ signal }) =>
      api.requests(`?application=${encodeURIComponent(appId)}&limit=20`, signal),
    refetchInterval: 8_000,
    retry: false,
  })

  const requestDetailQuery = useQuery({
    queryKey: ['admin-request-details', selectedRequest?.id],
    queryFn: ({ signal }) => api.requestDetails(selectedRequest!.id, signal),
    enabled: Boolean(selectedRequest && !selectedRequest.task_id),
    retry: false,
  })

  const rows = activityQuery.data?.data ?? []
  const accountById = new Map(accounts.map((a) => [a.id, a.name]))

  function handleOpenRow(row: RequestRow) {
    if (row.task_id) {
      void navigate({
        to: '/activity/tasks/$taskId',
        params: { taskId: row.task_id },
      })
      return
    }
    setSelectedRequest(row)
  }

  function goToPlayground() {
    setPreselectedPlaygroundApp(appId)
    void navigate({ to: '/playground', search: { profile: undefined } })
  }

  const detailData = (requestDetailQuery.data ?? selectedRequest ?? {}) as Record<string, unknown>
  const detailReqBody =
    detailData.request_body && typeof detailData.request_body === 'object'
      ? (detailData.request_body as Record<string, unknown>)
      : undefined
  const detailResBody =
    detailData.response_body && typeof detailData.response_body === 'object'
      ? (detailData.response_body as Record<string, unknown>)
      : undefined
  const detailMessages = Array.isArray(detailReqBody?.messages)
    ? (detailReqBody.messages as { role?: string; content?: string }[])
    : []

  return (
    <>
      <Card
        title="Recent activity"
        description="Last 20 requests sent by this app. Select any entry to inspect its trace."
      >
        {activityQuery.error ? (
          <ErrorCard
            title="Could not load app activity"
            error={activityQuery.error}
            onRetry={() => void activityQuery.refetch()}
          />
        ) : activityQuery.isLoading ? (
          <SkeletonList rows={5} />
        ) : rows.length === 0 ? (
          <EmptyState
            icon={<Activity size={20} />}
            title="No requests recorded yet"
            description="Requests from this app will appear here once it calls the gateway."
            action={
              <Button variant="primary" icon={<Play size={15} />} onClick={goToPlayground}>
                Try in Playground
              </Button>
            }
          />
        ) : (
          <div className="g-list-rows">
            {rows.map((r) => {
              const accName = r.account_id ? accountById.get(r.account_id) : undefined
              const hasTokens =
                typeof r.input_tokens === 'number' || typeof r.output_tokens === 'number'
              return (
                <button
                  key={r.id}
                  type="button"
                  className="g-list-row is-clickable"
                  onClick={() => handleOpenRow(r)}
                >
                  <div className="g-list-row-main">
                    <ProviderMark engine={r.engine} size="sm" />
                    <div className="g-list-row-text">
                      <span className="g-list-row-title">
                        {r.profile}
                        {r.model ? ` · ${r.model}` : ''}
                      </span>
                      <span className="g-list-row-sub">
                        <span>{r.engine ? engineLabel(r.engine) : r.kind}</span>
                        {accName && (
                          <>
                            <span aria-hidden="true">·</span>
                            <span>{accName}</span>
                          </>
                        )}
                        {hasTokens && (
                          <>
                            <span aria-hidden="true">·</span>
                            <span className="g-mono">
                              {compactNumber(r.input_tokens)} in / {compactNumber(r.output_tokens)}{' '}
                              out
                            </span>
                          </>
                        )}
                        <span aria-hidden="true">·</span>
                        <span title={absoluteTime(r.started_at) || undefined}>
                          {relativeTime(r.started_at)}
                        </span>
                      </span>
                    </div>
                  </div>

                  <div className="g-list-row-end">
                    <span className="g-mono" style={{ fontSize: 'var(--text-xs)', color: 'var(--text-2)' }}>
                      {duration(r.duration_ms)}
                    </span>
                    <StatusPill status={r.status} />
                    <ChevronRight size={15} color="var(--text-3)" aria-hidden="true" />
                  </div>
                </button>
              )
            })}
          </div>
        )}
      </Card>

      <Sheet
        open={Boolean(selectedRequest)}
        onOpenChange={(open) => {
          if (!open) setSelectedRequest(null)
        }}
        wide
        title={selectedRequest ? `Request · ${selectedRequest.profile}` : 'Request trace'}
        description={
          selectedRequest
            ? `${selectedRequest.engine ? engineLabel(selectedRequest.engine) : selectedRequest.kind} · ${duration(selectedRequest.duration_ms)}`
            : undefined
        }
      >
        {selectedRequest && (
          <div className="g-form-stack">
            {Boolean(requestDetailQuery.error) && (
              <ErrorCard
                title="Could not load full request trace"
                error={requestDetailQuery.error}
                onRetry={() => void requestDetailQuery.refetch()}
              />
            )}

            <dl className="g-dl">
              <dt>Status</dt>
              <dd>
                <StatusPill status={selectedRequest.status} />
              </dd>
              <dt>Profile</dt>
              <dd>{selectedRequest.profile}</dd>
              <dt>Engine</dt>
              <dd>{selectedRequest.engine ? engineLabel(selectedRequest.engine) : '—'}</dd>
              <dt>Model</dt>
              <dd className="g-mono">{selectedRequest.model ?? '—'}</dd>
              <dt>Started</dt>
              <dd>{absoluteTime(selectedRequest.started_at) || '—'}</dd>
              <dt>Duration</dt>
              <dd className="g-mono">{duration(selectedRequest.duration_ms)}</dd>
            </dl>

            {requestDetailQuery.isLoading ? (
              <SkeletonList rows={3} />
            ) : (
              <>
                <Card title="Request">
                  {detailMessages.length > 0 ? (
                    <div className="g-form-stack">
                      {detailMessages.map((msg, idx) => (
                        <div key={idx} className="g-form-stack" style={{ gap: '4px' }}>
                          <span className="g-field-label" style={{ textTransform: 'capitalize' }}>
                            {msg.role ?? 'user'}
                          </span>
                          <pre className="g-code-pre" style={{ borderRadius: 'var(--radius-sm)', background: 'var(--surface-2)' }}>
                            {String(msg.content ?? '')}
                          </pre>
                        </div>
                      ))}
                    </div>
                  ) : detailReqBody ? (
                    <pre className="g-code-pre">{JSON.stringify(detailReqBody, null, 2)}</pre>
                  ) : (
                    <span className="g-field-hint">
                      Request body capture is disabled or unavailable for this entry.
                    </span>
                  )}
                </Card>

                <Card title="Response">
                  {typeof detailResBody?.text === 'string' && detailResBody.text ? (
                    <div className="g-play-markdown">
                      <Suspense fallback={<SkeletonList rows={2} />}>
                        <MarkdownView markdown={detailResBody.text} />
                      </Suspense>
                    </div>
                  ) : detailResBody ? (
                    <pre className="g-code-pre">{JSON.stringify(detailResBody, null, 2)}</pre>
                  ) : (
                    <span className="g-field-hint">
                      Response body capture is disabled or unavailable for this entry.
                    </span>
                  )}
                </Card>
              </>
            )}
          </div>
        )}
      </Sheet>
    </>
  )
}
