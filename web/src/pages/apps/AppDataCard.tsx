import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import type { Api, Application } from '../../api'
import { useAuth } from '../../app/AuthContext'
import { Button, Card, Dialog, ErrorCard, Field, TextInput } from '../../components'

type AppDataCounts = {
  tasks: number
  task_events: number
  task_inputs: number
  requests: number
  files: number
  webhook_deliveries: number
  sessions: number
}

type AppDataPreview = {
  application_id: string
  name: string
  active_tasks: number
  counts: AppDataCounts
  scope: string
}

export function AppDataCard({ app, api }: { app: Application; api: Api }) {
  const { isAdmin } = useAuth()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [preview, setPreview] = useState<AppDataPreview | null>(null)
  const [loading, setLoading] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState<unknown>(null)

  async function openPreview() {
    setOpen(true)
    setLoading(true)
    setError(null)
    setPreview(null)
    setConfirm('')
    try {
      setPreview(await api.request<AppDataPreview>(`/admin/v1/applications/${encodeURIComponent(app.id)}/data`))
    } catch (err) {
      setError(err)
    } finally {
      setLoading(false)
    }
  }

  async function deleteData() {
    if (!preview || confirm !== app.name || preview.active_tasks > 0) return
    setDeleting(true)
    setError(null)
    try {
      await api.request(`/admin/v1/applications/${encodeURIComponent(app.id)}/data`, {
        method: 'DELETE',
        body: JSON.stringify({ confirm }),
      })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['applications'] }),
        queryClient.invalidateQueries({ queryKey: ['application-details', app.id] }),
        queryClient.invalidateQueries({ queryKey: ['activity'] }),
        queryClient.invalidateQueries({ queryKey: ['tasks'] }),
        queryClient.invalidateQueries({ queryKey: ['usage'] }),
      ])
      setOpen(false)
      toast.success(`Deleted data for "${app.name}"`)
    } catch (err) {
      setError(err)
      toast.error(err instanceof Error ? err.message : 'Could not delete app data')
    } finally {
      setDeleting(false)
    }
  }

  return (
    <>
      <Card
        className="g-danger-card"
        title="Delete app data"
        description="Permanently remove this app's tasks, requests, files, webhook deliveries and session state. Keys, settings, app details and audit history remain."
      >
        <div>
          <Button
            variant="danger"
            size="md"
            disabled={!isAdmin}
            onClick={() => void openPreview()}
            title={!isAdmin ? 'Admin role required' : undefined}
          >
            <Trash2 size={14} aria-hidden="true" />
            Delete app data
          </Button>
        </div>
      </Card>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!deleting) setOpen(next)
        }}
        title={`Delete data for ${app.name}?`}
        description="This is irreversible. The app, its keys and its settings stay in place."
        size="md"
        footer={
          <>
            <Button variant="ghost" disabled={deleting} onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="danger"
              loading={deleting}
              disabled={!preview || loading || preview.active_tasks > 0 || confirm !== app.name}
              onClick={() => void deleteData()}
            >
              Delete app data
            </Button>
          </>
        }
      >
        {error ? <ErrorCard title="Could not load or delete app data" error={error} onRetry={() => void openPreview()} /> : null}
        {loading ? <p className="g-field-hint">Loading data counts…</p> : null}
        {preview ? (
          <div className="g-form-stack">
            <p className="g-field-hint">{preview.scope}</p>
            {preview.active_tasks > 0 ? (
              <p role="alert">This app has {preview.active_tasks} queued or running tasks. Wait for them to finish before deleting data.</p>
            ) : null}
            <dl className="g-data-counts">
              <dt>Tasks</dt><dd>{preview.counts.tasks}</dd>
              <dt>Task events</dt><dd>{preview.counts.task_events}</dd>
              <dt>Task inputs</dt><dd>{preview.counts.task_inputs}</dd>
              <dt>Requests</dt><dd>{preview.counts.requests}</dd>
              <dt>Files</dt><dd>{preview.counts.files}</dd>
              <dt>Webhook deliveries</dt><dd>{preview.counts.webhook_deliveries}</dd>
              <dt>Sessions</dt><dd>{preview.counts.sessions} (session volumes are queued for worker cleanup)</dd>
            </dl>
            <Field
              label={`Type "${app.name}" to confirm`}
              htmlFor="delete-app-data-confirm"
              hint="Required confirmation for a destructive action"
            >
              <TextInput
                id="delete-app-data-confirm"
                value={confirm}
                autoComplete="off"
                onChange={(e) => setConfirm(e.target.value)}
                placeholder={app.name}
              />
            </Field>
          </div>
        ) : null}
      </Dialog>
    </>
  )
}
