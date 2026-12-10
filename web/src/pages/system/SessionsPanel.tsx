import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import {
  Badge,
  Button,
  Card,
  ConfirmDialog,
  EmptyState,
  ErrorCard,
  SkeletonList,
  StatusPill,
} from '../../components'
import { engineLabel } from '../../lib/engines'
import { formatDateTime, formatRelativeTime, useApi } from './shared'

const POLL_INTERVAL_MS = 5000

export function SessionsPanel() {
  const api = useApi()
  const queryClient = useQueryClient()
  const sessionsQuery = useQuery({
    queryKey: ['admin-sessions'],
    queryFn: ({ signal }) => api.adminSessions('?limit=100', signal),
    refetchInterval: POLL_INTERVAL_MS,
    retry: false,
  })
  const removeMutation = useMutation({
    mutationFn: (id: string) => api.deleteAdminSession(id),
    onSuccess: async () => {
      toast.success('Session removal queued')
      await queryClient.invalidateQueries({ queryKey: ['admin-sessions'] })
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Could not remove session')
    },
  })

  const sessions = sessionsQuery.data?.data ?? []

  return (
    <div className="g-stack">
      <Card
        title="CLI sessions"
        description="Conversations pinned to one engine and account. Removing a session signs out its saved CLI state after the current turn; the worker then deletes its volume."
      >
        {sessionsQuery.isLoading ? (
          <SkeletonList rows={3} />
        ) : sessionsQuery.error ? (
          <ErrorCard
            title="Could not load sessions"
            error={sessionsQuery.error}
            onRetry={() => void sessionsQuery.refetch()}
          />
        ) : sessions.length === 0 ? (
          <EmptyState
            title="No sessions"
            description="Sessions appear when an application starts a conversation with POST /v1/sessions."
          />
        ) : (
          <div className="g-stack">
            {sessions.map((session) => {
              const state = session.delete_requested
                ? { status: 'disabled', label: 'Deleting' }
                : session.busy_task_id
                  ? { status: 'running', label: 'Busy' }
                  : { status: 'connected', label: 'Idle' }
              const workspacePath = session.workspace?.trim() || ''
              const workspaceMode = session.workspace_copy
                ? 'copy'
                : session.workspace_writable
                  ? 'write'
                  : 'read-only'
              return (
                <div key={session.id} className="g-list-row">
                  <div>
                    <strong>{session.application || 'Unknown application'}</strong>
                    <div className="g-list-row-sub">
                      {session.profile} · {engineLabel(session.engine)}
                      {session.account ? ` · ${session.account}` : ''}
                    </div>
                    <div className="g-list-row-sub g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                      <span>
                        Workspace:{' '}
                        {workspacePath ? (
                          <span className="g-mono">{workspacePath}</span>
                        ) : (
                          'none'
                        )}
                      </span>
                      {workspacePath && (
                        <Badge
                          size="sm"
                          variant={
                            workspaceMode === 'write'
                              ? 'warn'
                              : workspaceMode === 'copy'
                                ? 'info'
                                : 'neutral'
                          }
                        >
                          {workspaceMode}
                        </Badge>
                      )}
                    </div>
                    <div className="g-list-row-sub">
                      Last used {formatRelativeTime(session.last_used_at, 'never')} · created{' '}
                      {formatDateTime(session.created_at)}
                    </div>
                    {session.busy_task_id && (
                      <div className="g-list-row-sub g-mono">task {session.busy_task_id}</div>
                    )}
                  </div>
                  <div className="g-list-row-end">
                    <StatusPill status={state.status} label={state.label} />
                    <ConfirmDialog
                      title="Remove this session?"
                      description={`The conversation for "${session.application}" (${session.profile}) will be signed out and its saved CLI volume deleted. The application must create a new session to continue.`}
                      confirmLabel="Remove session"
                      trigger={
                        <Button
                          variant="ghost"
                          size="sm"
                          icon={<Trash2 size={14} />}
                          disabled={session.delete_requested || session.busy_task_id != null}
                        >
                          Remove
                        </Button>
                      }
                      onConfirm={async () => {
                        await removeMutation.mutateAsync(session.id)
                      }}
                    />
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </Card>
    </div>
  )
}
