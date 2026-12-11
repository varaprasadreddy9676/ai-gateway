import { useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound, RefreshCw, RotateCcw, ShieldAlert, Webhook } from 'lucide-react'
import { toast } from 'sonner'
import {
  type Api,
  type Application,
  type WebhookDelivery,
  type WebhookRotationResult,
} from '../../api'
import { useAuth } from '../../app/AuthContext'
import {
  Badge,
  Banner,
  Button,
  Card,
  CodeBlock,
  ConfirmDialog,
  CopyText,
  EmptyState,
  ErrorCard,
  Field,
  Select,
  Sheet,
  SkeletonList,
  StatCard,
  StatusPill,
  TextInput,
} from '../../components'

export interface AppWebhooksTabProps {
  app: Application
  api: Api
}

function deliveryStatusPill(status: string): 'connected' | 'queued' | 'expired' | 'failed' | 'unknown' {
  switch (status) {
    case 'delivered':
      return 'connected'
    case 'pending':
    case 'delivering':
      return 'queued'
    case 'retry':
      return 'expired'
    case 'dead':
      return 'failed'
    default:
      return 'unknown'
  }
}

export function AppWebhooksTab({ app, api }: AppWebhooksTabProps) {
  const { isAdmin } = useAuth()
  const qc = useQueryClient()
  const [statusFilter, setStatusFilter] = useState('')
  const [eventFilter, setEventFilter] = useState('')
  const [selected, setSelected] = useState<WebhookDelivery | null>(null)
  const [revealedSecret, setRevealedSecret] = useState<WebhookRotationResult | null>(null)

  const healthQuery = useQuery({
    queryKey: ['webhook-health', app.id],
    queryFn: ({ signal }) => api.webhookHealth(app.id, signal),
  })

  const deliveriesQuery = useInfiniteQuery({
    queryKey: ['webhook-deliveries', app.id, statusFilter, eventFilter],
    initialPageParam: '',
    queryFn: ({ pageParam, signal }) => {
      const qs = new URLSearchParams()
      if (statusFilter) qs.set('status', statusFilter)
      if (eventFilter.trim()) qs.set('event', eventFilter.trim())
      if (pageParam) qs.set('cursor', pageParam)
      const q = qs.toString()
      return api.webhookDeliveries(app.id, q ? `?${q}` : '', signal)
    },
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
  })

  const retryMutation = useMutation({
    mutationFn: (deliveryId: number) => api.retryWebhookDelivery(app.id, deliveryId),
    onSuccess: async (updated) => {
      setSelected(updated)
      await qc.invalidateQueries({ queryKey: ['webhook-deliveries', app.id] })
      await qc.invalidateQueries({ queryKey: ['webhook-health', app.id] })
      toast.success(`Queued retry for delivery #${updated.id}`)
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Retry failed'),
  })

  const rotateMutation = useMutation({
    mutationFn: () => api.rotateWebhookSecret(app.id),
    onSuccess: async (res) => {
      setRevealedSecret(res)
      await qc.invalidateQueries({ queryKey: ['webhook-health', app.id] })
      toast.success(`Rotated webhook secret to ${res.key_id}`)
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Secret rotation failed'),
  })

  const health = healthQuery.data
  const deliveries = useMemo(
    () => deliveriesQuery.data?.pages.flatMap((p) => p.items) ?? [],
    [deliveriesQuery.data],
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-4)' }}>
      {healthQuery.error && (
        <ErrorCard
          title="Could not load webhook health"
          error={healthQuery.error}
          onRetry={() => void healthQuery.refetch()}
        />
      )}

      {revealedSecret && (
        <Banner
          tone="warning"
          art={null}
          dismissible
          onDismiss={() => setRevealedSecret(null)}
          title={`New signing secret (${revealedSecret.key_id}) — copy now, shown once`}
          description={`Previous key ${revealedSecret.prev_key_id} stays active until ${new Date(revealedSecret.overlap_expires_at).toLocaleString()}.`}
          action={{
            label: 'Copy secret',
            onClick: () => {
              void navigator.clipboard?.writeText(revealedSecret.secret)
              toast.success('Webhook signing secret copied')
            },
          }}
        />
      )}

      {revealedSecret && (
        <Card title="New webhook signing secret">
          <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-3)', flexWrap: 'wrap' }}>
            <CopyText value={revealedSecret.secret} label="signing secret" />
            <span className="g-muted" style={{ fontSize: 'var(--text-xs)' }}>
              Active key ID: <code className="g-mono">{revealedSecret.key_id}</code>
            </span>
          </div>
        </Card>
      )}

      <div className="g-usage-stats">
        <StatCard
          label="Delivered"
          value={health?.delivered}
          loading={healthQuery.isLoading}
          hint={health?.last_success_at ? `Last success ${new Date(health.last_success_at).toLocaleString()}` : 'No successful deliveries yet'}
        />
        <StatCard
          label="Retrying / Pending"
          value={health ? health.retry + health.pending : undefined}
          loading={healthQuery.isLoading}
          hint={health ? `${health.retry} retry · ${health.pending} pending` : ''}
        />
        <StatCard
          label="Dead letters"
          value={health?.dead}
          loading={healthQuery.isLoading}
          hint={health?.dead ? 'Requires attention or manual retry' : 'No permanently failed callbacks'}
        />
        <StatCard
          label="Active signing key"
          value={health?.configured ? health.key_id || 'k1' : 'Not set'}
          loading={healthQuery.isLoading}
          hint={
            health?.secret_expires_at && Date.parse(health.secret_expires_at) > Date.now()
              ? `Overlap with ${health.prev_key_id} until ${new Date(health.secret_expires_at).toLocaleTimeString()}`
              : health?.url || 'Configure endpoint in Settings tab'
          }
        />
      </div>

      <Card
        title="Endpoint & signing rotation"
        description={health?.url ? `Delivering signed POST events to ${health.url}` : 'No webhook endpoint configured for this application.'}
        action={
          <div style={{ display: 'flex', gap: 'var(--space-2)', alignItems: 'center' }}>
            <StatusPill status={health?.configured ? 'connected' : 'unknown'} label={health?.configured ? 'Configured' : 'Not set'} />
            <ConfirmDialog
              title="Rotate webhook signing secret?"
              description="A new signing secret will be issued immediately. The previous secret remains valid during the configured overlap window."
              trigger={
                <>
                  <KeyRound size={14} aria-hidden="true" />
                  Rotate secret
                </>
              }
              triggerVariant="secondary"
              triggerSize="sm"
              confirmLabel="Rotate secret"
              disabled={!isAdmin || !health?.configured || rotateMutation.isPending}
              onConfirm={async () => {
                await rotateMutation.mutateAsync()
              }}
            />
          </div>
        }
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 'var(--space-3)' }}>
          <div style={{ display: 'flex', gap: 'var(--space-3)', flexWrap: 'wrap', alignItems: 'flex-end' }}>
            <div style={{ width: 180 }}>
              <Select
                label="Status"
                value={statusFilter}
                onChange={setStatusFilter}
                options={[
                  { value: '', label: 'All statuses' },
                  { value: 'delivered', label: 'Delivered' },
                  { value: 'retry', label: 'Retrying' },
                  { value: 'pending', label: 'Pending' },
                  { value: 'dead', label: 'Dead letter' },
                ]}
              />
            </div>
            <Field label="Event" htmlFor="wh-event-filter">
              <TextInput
                id="wh-event-filter"
                value={eventFilter}
                onChange={(e) => setEventFilter(e.target.value)}
                placeholder="task.succeeded, budget.alert…"
              />
            </Field>
          </div>
          <Button
            size="sm"
            variant="ghost"
            icon={<RefreshCw size={13} className={deliveriesQuery.isFetching ? 'g-spin' : undefined} />}
            onClick={() => {
              void healthQuery.refetch()
              void deliveriesQuery.refetch()
            }}
          >
            Refresh
          </Button>
        </div>

        <div style={{ marginTop: 'var(--space-4)' }}>
          {deliveriesQuery.error ? (
            <ErrorCard
              title="Could not load webhook deliveries"
              error={deliveriesQuery.error}
              onRetry={() => void deliveriesQuery.refetch()}
            />
          ) : deliveriesQuery.isLoading ? (
            <SkeletonList rows={5} rowHeight={42} />
          ) : deliveries.length === 0 ? (
            <EmptyState
              icon={<Webhook size={20} />}
              title="No webhook deliveries recorded"
              description={
                health?.configured
                  ? 'Terminal task events and budget alerts will appear here with delivery attempts and responses.'
                  : 'Configure a webhook endpoint in the Settings tab to start delivering signed events.'
              }
            />
          ) : (
            <>
              <div className="g-table-wrap">
                <table className="g-table" aria-label="Webhook deliveries">
                  <thead>
                    <tr>
                      <th>Event</th>
                      <th>Task</th>
                      <th>Status</th>
                      <th className="is-num">Attempts</th>
                      <th>Last code / error</th>
                      <th>Next attempt / Delivered</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {deliveries.map((d) => (
                      <tr key={d.id} onClick={() => setSelected(d)} style={{ cursor: 'pointer' }}>
                        <td className="g-mono">{d.event}</td>
                        <td className="g-mono">{d.task_id ? d.task_id.slice(0, 12) : '—'}</td>
                        <td>
                          <StatusPill status={deliveryStatusPill(d.status)} label={d.status} />
                        </td>
                        <td className="is-num g-mono">{d.attempts}</td>
                        <td className="g-muted" style={{ maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {d.last_status_code ? `HTTP ${d.last_status_code}` : ''}
                          {d.last_error ? `${d.last_status_code ? ' · ' : ''}${d.last_error}` : d.last_status_code ? '' : '—'}
                        </td>
                        <td className="g-muted">
                          {d.delivered_at
                            ? new Date(d.delivered_at).toLocaleString()
                            : d.next_attempt_at
                              ? new Date(d.next_attempt_at).toLocaleString()
                              : '—'}
                        </td>
                        <td className="is-action">
                          {(d.status === 'dead' || d.status === 'retry') && isAdmin && (
                            <Button
                              size="sm"
                              variant="secondary"
                              icon={<RotateCcw size={12} />}
                              disabled={retryMutation.isPending}
                              onClick={(e) => {
                                e.stopPropagation()
                                retryMutation.mutate(d.id)
                              }}
                            >
                              Retry
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              {deliveriesQuery.hasNextPage && (
                <div style={{ marginTop: 'var(--space-3)', display: 'flex', justifyContent: 'center' }}>
                  <Button
                    size="sm"
                    variant="secondary"
                    loading={deliveriesQuery.isFetchingNextPage}
                    onClick={() => void deliveriesQuery.fetchNextPage()}
                  >
                    Load more
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </Card>

      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) setSelected(null)
        }}
        wide
        title={selected ? `Delivery #${selected.id} · ${selected.event}` : 'Webhook delivery'}
        description={selected ? `Created ${new Date(selected.created_at).toLocaleString()}` : undefined}
      >
        {selected && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-4)' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 'var(--space-2)' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)' }}>
                <StatusPill status={deliveryStatusPill(selected.status)} label={selected.status} />
                <Badge size="sm" variant="neutral">{selected.attempts} attempts</Badge>
                {selected.last_status_code && <Badge size="sm" variant="neutral">HTTP {selected.last_status_code}</Badge>}
              </div>
              {(selected.status === 'dead' || selected.status === 'retry') && isAdmin && (
                <Button
                  size="sm"
                  variant="primary"
                  icon={<RotateCcw size={13} />}
                  loading={retryMutation.isPending}
                  onClick={() => retryMutation.mutate(selected.id)}
                >
                  Retry delivery
                </Button>
              )}
            </div>

            {selected.status === 'dead' && (
              <Banner
                tone="warning"
                art={null}
                dismissible={false}
                title="Why it stopped"
                description={
                  selected.last_status_code && selected.last_status_code >= 400 && selected.last_status_code < 500 && selected.last_status_code !== 408 && selected.last_status_code !== 429
                    ? `Endpoint returned non-retryable HTTP ${selected.last_status_code}. Fix the receiver or URL and click Retry delivery.`
                    : `Exhausted retry attempts (${selected.last_error || 'delivery error'}).`
                }
              />
            )}

            {selected.task_id && (
              <div>
                <Link to="/activity/tasks/$taskId" params={{ taskId: selected.task_id }} className="g-inline-link">
                  <ShieldAlert size={13} style={{ verticalAlign: -2, marginRight: 4 }} />
                  Open task {selected.task_id.slice(0, 14)}
                </Link>
              </div>
            )}

            <CodeBlock
              label="Request headers (redacted)"
              code={JSON.stringify(selected.request_headers ?? {}, null, 2)}
            />

            <CodeBlock
              label="Payload"
              code={JSON.stringify(selected.payload ?? {}, null, 2)}
            />

            {selected.response_snippet && (
              <CodeBlock label="Response snippet" code={selected.response_snippet} />
            )}
          </div>
        )}
      </Sheet>
    </div>
  )
}
