import { useEffect, useState, type FormEvent } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import type { Api, Application } from '../../api'
import {
  Button,
  Card,
  ConfirmDialog,
  ErrorCard,
  Field,
  StatusPill,
  TextInput,
} from '../../components'

export interface AppSettingsTabProps {
  app: Application
  api: Api
}

export function AppSettingsTab({ app, api }: AppSettingsTabProps) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [name, setName] = useState(app.name)
  const [group, setGroup] = useState(app.group_name ?? '')
  const [error, setError] = useState<unknown>(null)

  useEffect(() => {
    setName(app.name)
    setGroup(app.group_name ?? '')
  }, [app.id, app.name, app.group_name])

  const trimmedName = name.trim()
  const trimmedGroup = group.trim()
  const isDirty = trimmedName !== app.name || trimmedGroup !== (app.group_name ?? '')
  const canSave = trimmedName.length > 0 && isDirty

  const updateMutation = useMutation({
    mutationFn: (payload: { name: string; group_name?: string; disabled: boolean }) =>
      api.request<Application>(`/admin/v1/applications/${encodeURIComponent(app.id)}`, {
        method: 'PUT',
        body: JSON.stringify(payload),
      }),
    onSuccess: async (updated) => {
      setError(null)
      await queryClient.invalidateQueries({ queryKey: ['applications'] })
      await queryClient.invalidateQueries({ queryKey: ['application-details', app.id] })
      toast.success(
        updated.disabled !== app.disabled
          ? updated.disabled
            ? `Disabled "${updated.name}"`
            : `Enabled "${updated.name}"`
          : `Saved changes to "${updated.name}"`,
      )
    },
    onError: (err) => {
      setError(err)
      toast.error(err instanceof Error ? err.message : 'Could not update app')
    },
  })

  async function handleDelete() {
    try {
      await api.request<void>(`/admin/v1/applications/${encodeURIComponent(app.id)}`, {
        method: 'DELETE',
      })
      await queryClient.invalidateQueries({ queryKey: ['applications'] })
      await queryClient.invalidateQueries({ queryKey: ['application-details'] })
      toast.success(`Deleted app "${app.name}"`)
      void navigate({ to: '/apps' })
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not delete app')
      throw err
    }
  }

  function handleSave(e: FormEvent) {
    e.preventDefault()
    if (!canSave || updateMutation.isPending) return
    updateMutation.mutate({
      name: trimmedName,
      ...(trimmedGroup ? { group_name: trimmedGroup } : {}),
      disabled: app.disabled,
    })
  }

  return (
    <div className="g-settings-stack">
      {Boolean(error) && (
        <ErrorCard
          title="Could not update app"
          error={error}
          onRetry={() => {
            if (updateMutation.variables && !updateMutation.isPending) {
              updateMutation.mutate(updateMutation.variables)
            }
          }}
        />
      )}

      <Card title="App identity" description="Rename this app or update its optional group label.">
        <form className="g-form-stack" onSubmit={handleSave}>
          <div className="g-form-row">
            <Field label="App name" htmlFor="settings-app-name" required>
              <TextInput
                id="settings-app-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
              />
            </Field>
            <Field label="Group" htmlFor="settings-app-group" hint="Optional">
              <TextInput
                id="settings-app-group"
                value={group}
                onChange={(e) => setGroup(e.target.value)}
                placeholder="e.g. production"
              />
            </Field>
          </div>
          <div>
            <Button
              type="submit"
              variant="primary"
              loading={updateMutation.isPending}
              disabled={!canSave}
            >
              Save changes
            </Button>
          </div>
        </form>
      </Card>

      <Card
        title="App status"
        description="Disabled apps reject all incoming requests using their keys without deleting keys or history."
        action={
          <StatusPill
            status={app.disabled ? 'disabled' : 'connected'}
            label={app.disabled ? 'Disabled' : 'Active'}
          />
        }
      >
        <div>
          {app.disabled ? (
            <Button
              variant="secondary"
              loading={updateMutation.isPending}
              onClick={() =>
                updateMutation.mutate({
                  name: app.name,
                  ...(app.group_name ? { group_name: app.group_name } : {}),
                  disabled: false,
                })
              }
            >
              Enable app
            </Button>
          ) : (
            <ConfirmDialog
              title={`Disable ${app.name}?`}
              description="New requests using this app's API keys will be rejected until you re-enable it."
              trigger="Disable app"
              triggerVariant="secondary"
              triggerSize="md"
              confirmLabel="Disable app"
              tone="danger"
              disabled={updateMutation.isPending}
              onConfirm={async () => {
                await updateMutation.mutateAsync({
                  name: app.name,
                  ...(app.group_name ? { group_name: app.group_name } : {}),
                  disabled: true,
                })
              }}
            />
          )}
        </div>
      </Card>

      <Card
        className="g-danger-card"
        title="Delete app"
        description="Permanently remove this app and revoke all its API keys. This cannot be undone."
      >
        <div>
          <ConfirmDialog
            title={`Delete ${app.name}?`}
            description="This permanently removes the app and revokes all its API keys. Any client using them will stop working."
            trigger={
              <>
                <Trash2 size={14} aria-hidden="true" />
                Delete app
              </>
            }
            triggerVariant="danger"
            triggerSize="md"
            confirmLabel="Delete app"
            onConfirm={handleDelete}
          />
        </div>
      </Card>
    </div>
  )
}
