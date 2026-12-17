import { useEffect, useState, type FormEvent } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { useAuth } from '../../app/AuthContext'
import type { Api, Application } from '../../api'
import { WorkspaceAccessCard } from './WorkspaceAccessCard'
import { AppDataCard } from './AppDataCard'
import {
  Button,
  Card,
  ConfirmDialog,
  ErrorCard,
  Field,
  Select,
  StatusPill,
  TextInput,
} from '../../components'

const PRIORITY_OPTIONS = [
  { value: '1', label: '1 — Highest' },
  { value: '2', label: '2 — High' },
  { value: '3', label: '3 — Normal' },
  { value: '4', label: '4 — Low' },
]

export interface AppSettingsTabProps {
  app: Application
  api: Api
  budgetSpentUsd?: number
}

export function AppSettingsTab({ app, api, budgetSpentUsd }: AppSettingsTabProps) {
  const { canManageBudgets, canManageApps } = useAuth()
  const readOnly = !canManageApps
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [name, setName] = useState(app.name)
  const [group, setGroup] = useState(app.group_name ?? '')
  const [maxInflight, setMaxInflight] = useState(String(app.max_inflight ?? 0))
  const [priority, setPriority] = useState(String(app.priority ?? 2))
  const [budget, setBudget] = useState(String(app.budget_usd ?? 0))
  const [budgetAlert, setBudgetAlert] = useState(String(app.budget_alert_pct ?? 80))
  const [budgetBasis, setBudgetBasis] = useState(app.budget_basis || 'reported_only')
  const [taskRetention, setTaskRetention] = useState(app.task_retention_hours == null ? '' : String(app.task_retention_hours))
  const [requestRetention, setRequestRetention] = useState(app.request_retention_hours == null ? '' : String(app.request_retention_hours))
  const [fileRetention, setFileRetention] = useState(app.file_retention_hours == null ? '' : String(app.file_retention_hours))
  const [error, setError] = useState<unknown>(null)
  const retentionValue = (raw: string): number | null => raw.trim() === '' ? null : Number(raw)
  const retentionValid = (raw: string): boolean => raw.trim() === '' || (Number.isInteger(Number(raw)) && Number(raw) >= 0 && Number(raw) <= 87600)
  const [webhookUrl, setWebhookUrl] = useState(app.webhook_url ?? '')
  const [webhookSecret, setWebhookSecret] = useState('')
  const [webhookError, setWebhookError] = useState<unknown>(null)

  useEffect(() => {
    setName(app.name)
    setGroup(app.group_name ?? '')
    setMaxInflight(String(app.max_inflight ?? 0))
    setPriority(String(app.priority ?? 2))
    setBudget(String(app.budget_usd ?? 0))
    setBudgetAlert(String(app.budget_alert_pct ?? 80))
    setBudgetBasis(app.budget_basis || 'reported_only')
    setTaskRetention(app.task_retention_hours == null ? '' : String(app.task_retention_hours))
    setRequestRetention(app.request_retention_hours == null ? '' : String(app.request_retention_hours))
    setFileRetention(app.file_retention_hours == null ? '' : String(app.file_retention_hours))
  }, [app.id, app.name, app.group_name, app.max_inflight, app.priority, app.budget_usd, app.budget_alert_pct, app.budget_basis, app.task_retention_hours, app.request_retention_hours, app.file_retention_hours])

  useEffect(() => {
    setWebhookUrl(app.webhook_url ?? '')
    setWebhookSecret('')
    setWebhookError(null)
  }, [app.id, app.webhook_url, app.webhook_secret_set])

  const trimmedName = name.trim()
  const trimmedGroup = group.trim()
  const inflight = Number(maxInflight)
  const inflightValid = maxInflight.trim() !== '' && Number.isInteger(inflight) && inflight >= 0
  const storedInflight = app.max_inflight ?? 0
  const storedPriority = app.priority ?? 2
  const budgetValue = Number(budget)
  const budgetValid = budget.trim() !== '' && Number.isFinite(budgetValue) && budgetValue >= 0
  const alertValue = Number(budgetAlert)
  const alertValid =
    budgetAlert.trim() !== '' && Number.isInteger(alertValue) && alertValue >= 1 && alertValue <= 100
  const taskRetentionValue = retentionValue(taskRetention)
  const requestRetentionValue = retentionValue(requestRetention)
  const fileRetentionValue = retentionValue(fileRetention)
  const retentionDirty =
    taskRetentionValue !== (app.task_retention_hours ?? null) ||
    requestRetentionValue !== (app.request_retention_hours ?? null) ||
    fileRetentionValue !== (app.file_retention_hours ?? null)
  const retentionFieldsValid = retentionValid(taskRetention) && retentionValid(requestRetention) && retentionValid(fileRetention)
  const isDirty =
    trimmedName !== app.name ||
    trimmedGroup !== (app.group_name ?? '') ||
    inflight !== storedInflight ||
    Number(priority) !== storedPriority ||
    budgetValue !== (app.budget_usd ?? 0) ||
    alertValue !== (app.budget_alert_pct ?? 80) ||
    budgetBasis !== (app.budget_basis || 'reported_only') ||
    retentionDirty
  const canSave = trimmedName.length > 0 && inflightValid && budgetValid && alertValid && retentionFieldsValid && isDirty

  const updateMutation = useMutation({
    mutationFn: (payload: {
      name: string
      group_name?: string
      disabled: boolean
      max_inflight?: number
      priority?: number
      budget_usd?: number
      budget_alert_pct?: number
      budget_basis?: string
      task_retention_hours?: number | null
      request_retention_hours?: number | null
      file_retention_hours?: number | null
    }) =>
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
    if (!canSave || readOnly || updateMutation.isPending) return
    updateMutation.mutate({
      name: trimmedName,
      ...(trimmedGroup ? { group_name: trimmedGroup } : {}),
      disabled: app.disabled,
      max_inflight: inflight,
      priority: Number(priority),
      ...(canManageBudgets ? {
        budget_usd: budgetValue, budget_alert_pct: alertValue, budget_basis: budgetBasis,
        task_retention_hours: taskRetentionValue, request_retention_hours: requestRetentionValue, file_retention_hours: fileRetentionValue,
      } : {}),
    })
  }

  const trimmedWebhookUrl = webhookUrl.trim()
  const trimmedWebhookSecret = webhookSecret.trim()
  const hasSavedWebhook = Boolean(app.webhook_url)
  const webhookSecretSet = Boolean(app.webhook_secret_set)
  const webhookDirty =
    trimmedWebhookUrl !== (app.webhook_url ?? '') || trimmedWebhookSecret.length > 0
  const canSaveWebhook =
    trimmedWebhookUrl.length > 0 &&
    webhookDirty &&
    (webhookSecretSet ? trimmedWebhookSecret.length === 0 || trimmedWebhookSecret.length >= 16 : trimmedWebhookSecret.length >= 16)

  const saveWebhookMutation = useMutation({
    mutationFn: () =>
      api.setApplicationWebhook(app.id, {
        url: trimmedWebhookUrl,
        ...(trimmedWebhookSecret ? { secret: trimmedWebhookSecret } : {}),
      }),
    onSuccess: async () => {
      setWebhookError(null)
      setWebhookSecret('')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['applications'] }),
        queryClient.invalidateQueries({ queryKey: ['application-details', app.id] }),
      ])
      toast.success('Webhook saved')
    },
    onError: (err) => {
      setWebhookError(err)
      toast.error(err instanceof Error ? err.message : 'Could not save webhook')
    },
  })

  async function handleRemoveWebhook() {
    try {
      setWebhookError(null)
      await api.deleteApplicationWebhook(app.id)
      setWebhookUrl('')
      setWebhookSecret('')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['applications'] }),
        queryClient.invalidateQueries({ queryKey: ['application-details', app.id] }),
      ])
      toast.success('Webhook removed')
    } catch (err) {
      setWebhookError(err)
      toast.error(err instanceof Error ? err.message : 'Could not remove webhook')
      throw err
    }
  }

  function handleSaveWebhook(e: FormEvent) {
    e.preventDefault()
    if (!canSaveWebhook || saveWebhookMutation.isPending) return
    saveWebhookMutation.mutate()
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

      <Card
        title="App settings"
        description="Rename this app, update its group label, or cap how much work it can queue."
      >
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
          <div className="g-form-row">
            <Field
              label="Max in-flight tasks"
              htmlFor="settings-max-inflight"
              hint={inflightValid ? '0 uses the gateway default' : 'Enter a whole number, 0 or more'}
            >
              <TextInput
                id="settings-max-inflight"
                type="number"
                min={0}
                step={1}
                value={maxInflight}
                invalid={!inflightValid}
                onChange={(e) => setMaxInflight(e.target.value)}
              />
            </Field>
            <Field
              label="Queue priority"
              htmlFor="settings-priority"
              hint="Lower numbers are fetched first; use 3 or 4 for batch work"
            >
              <Select
                id="settings-priority"
                value={priority}
                onChange={setPriority}
                options={PRIORITY_OPTIONS}
              />
            </Field>
          </div>
          <div className="g-form-row">
            <Field
              label="Monthly budget (USD)"
              htmlFor="settings-budget"
              hint={
                !canManageBudgets
                  ? 'Admin role required to edit budgets'
                  : budgetValid && budgetSpentUsd !== undefined
                    ? `Spent this month: $${budgetSpentUsd.toFixed(2)} · 0 disables the budget`
                    : '0 disables the budget'
              }
              error={budgetValid ? undefined : 'Enter 0 or more'}
            >
              <TextInput
                id="settings-budget"
                type="number"
                min={0}
                step="0.01"
                value={budget}
                disabled={!canManageBudgets}
                invalid={!budgetValid}
                onChange={(e) => setBudget(e.target.value)}
              />
            </Field>
            <Field
              label="Budget alert threshold (%)"
              htmlFor="settings-budget-alert"
              hint={!canManageBudgets ? 'Admin role required' : 'One budget.alert webhook per month at this percentage'}
              error={alertValid ? undefined : 'Between 1 and 100'}
            >
              <TextInput
                id="settings-budget-alert"
                type="number"
                min={1}
                max={100}
                step={1}
                value={budgetAlert}
                disabled={!canManageBudgets}
                invalid={!alertValid}
                onChange={(e) => setBudgetAlert(e.target.value)}
              />
            </Field>
          </div>
          <Field
            label="Budget cost basis"
            htmlFor="settings-budget-basis"
            hint={`Effective basis: ${budgetBasis === 'include_estimated' ? 'Provider reported + model price estimates' : 'Provider reported costs only'}`}
          >
            <Select
              id="settings-budget-basis"
              value={budgetBasis}
              disabled={!canManageBudgets}
              onChange={setBudgetBasis}
              options={[
                { value: 'reported_only', label: 'Reported costs only (exclude estimates)' },
                { value: 'include_estimated', label: 'Include price-table estimates' },
              ]}
            />
          </Field>
          <div className="g-form-row">
            <Field
              label="Task retention (hours)"
              htmlFor="settings-task-retention"
              hint={!canManageBudgets ? 'Admin role required' : 'Empty inherits the gateway setting · 0 keeps tasks forever'}
              error={retentionValid(taskRetention) ? undefined : 'Between 0 and 87600 hours'}
            >
              <TextInput
                id="settings-task-retention"
                type="number"
                min={0}
                max={87600}
                step={1}
                value={taskRetention}
                placeholder="Inherit global"
                disabled={!canManageBudgets}
                invalid={!retentionValid(taskRetention)}
                onChange={(e) => setTaskRetention(e.target.value)}
              />
            </Field>
            <Field
              label="Request retention (hours)"
              htmlFor="settings-request-retention"
              hint={!canManageBudgets ? 'Admin role required' : 'Empty inherits the gateway setting · 0 keeps requests forever'}
              error={retentionValid(requestRetention) ? undefined : 'Between 0 and 87600 hours'}
            >
              <TextInput
                id="settings-request-retention"
                type="number"
                min={0}
                max={87600}
                step={1}
                value={requestRetention}
                placeholder="Inherit global"
                disabled={!canManageBudgets}
                invalid={!retentionValid(requestRetention)}
                onChange={(e) => setRequestRetention(e.target.value)}
              />
            </Field>
            <Field
              label="File retention (hours)"
              htmlFor="settings-file-retention"
              hint={!canManageBudgets ? 'Admin role required' : 'Empty inherits the gateway setting · 0 keeps files forever'}
              error={retentionValid(fileRetention) ? undefined : 'Between 0 and 87600 hours'}
            >
              <TextInput
                id="settings-file-retention"
                type="number"
                min={0}
                max={87600}
                step={1}
                value={fileRetention}
                placeholder="Inherit global"
                disabled={!canManageBudgets}
                invalid={!retentionValid(fileRetention)}
                onChange={(e) => setFileRetention(e.target.value)}
              />
            </Field>
          </div>
          <div>
            <Button
              type="submit"
              variant="primary"
              loading={updateMutation.isPending}
              disabled={!canSave || readOnly}
            >
              Save changes
            </Button>
          </div>
        </form>
      </Card>

      <Card
        title="Task webhooks"
        description="Send signed HTTP POST callbacks when an agent task completes, fails, times out, or is cancelled."
        action={
          <StatusPill
            status={hasSavedWebhook ? 'connected' : 'unknown'}
            label={hasSavedWebhook ? 'Configured' : 'Not set'}
          />
        }
      >
        <form className="g-form-stack" onSubmit={handleSaveWebhook}>
          {Boolean(webhookError) && (
            <ErrorCard
              title="Could not update webhook"
              error={webhookError}
              onRetry={() => {
                if (canSaveWebhook && !saveWebhookMutation.isPending) {
                  saveWebhookMutation.mutate()
                }
              }}
            />
          )}

          <div className="g-form-row">
            <Field
              label="Webhook URL"
              htmlFor="settings-webhook-url"
              hint="Must be a public HTTPS URL reachable by the gateway worker"
            >
              <TextInput
                id="settings-webhook-url"
                type="url"
                value={webhookUrl}
                onChange={(e) => setWebhookUrl(e.target.value)}
                placeholder="https://example.com/webhooks/ai-gateway"
              />
            </Field>
            <Field
              label="Signing secret"
              htmlFor="settings-webhook-secret"
              hint={
                webhookSecretSet
                  ? 'A secret is already stored. Leave blank to keep it, or enter >= 16 characters to rotate.'
                  : 'Required when setting a webhook (at least 16 characters, encrypted at rest).'
              }
            >
              <TextInput
                id="settings-webhook-secret"
                type="password"
                autoComplete="new-password"
                value={webhookSecret}
                onChange={(e) => setWebhookSecret(e.target.value)}
                placeholder={webhookSecretSet ? 'Leave blank to keep existing secret' : 'Minimum 16 characters'}
              />
            </Field>
          </div>

          <div className="g-row-wrap">
            <Button
              type="submit"
              variant="primary"
              loading={saveWebhookMutation.isPending}
              disabled={!canSaveWebhook}
            >
              Save webhook
            </Button>
            {hasSavedWebhook && (
              <ConfirmDialog
                title="Remove webhook?"
                description="The callback URL and stored signing secret will be deleted immediately."
                trigger="Remove webhook"
                triggerVariant="ghost"
                triggerSize="md"
                confirmLabel="Remove webhook"
                tone="danger"
                disabled={saveWebhookMutation.isPending}
                onConfirm={handleRemoveWebhook}
              />
            )}
          </div>
        </form>
      </Card>

      <WorkspaceAccessCard app={app} api={api} />

      <AppDataCard app={app} api={api} />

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
              disabled={readOnly}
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
              disabled={readOnly || updateMutation.isPending}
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
            disabled={readOnly}
            onConfirm={handleDelete}
          />
        </div>
      </Card>
    </div>
  )
}
