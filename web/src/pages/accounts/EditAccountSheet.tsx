import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { Account } from '../../api'
import { Button, ErrorCard, Field, Sheet, Switch, TextInput } from '../../components'
import { useApi } from '../system/shared'

export interface EditAccountSheetProps {
  account: Account
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function EditAccountSheet({ account, open, onOpenChange }: EditAccountSheetProps) {
  const api = useApi()
  const queryClient = useQueryClient()

  const [name, setName] = useState(account.name)
  const [group, setGroup] = useState(account.group_name ?? '')
  const [concurrency, setConcurrency] = useState(String(account.max_concurrency))
  const [enabled, setEnabled] = useState(account.enabled)
  const [baseUrl, setBaseUrl] = useState(
    typeof account.config?.base_url === 'string' ? account.config.base_url : '',
  )
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) return
    setName(account.name)
    setGroup(account.group_name ?? '')
    setConcurrency(String(account.max_concurrency))
    setEnabled(account.enabled)
    setBaseUrl(typeof account.config?.base_url === 'string' ? account.config.base_url : '')
    setError(null)
  }, [account, open])

  const save = useMutation({
    mutationFn: async () => {
      const trimmedName = name.trim()
      if (!trimmedName) {
        throw new Error('Account name is required.')
      }
      const nextConfig: Record<string, unknown> = { ...(account.config ?? {}) }
      if (account.engine === 'ollama' || account.engine === 'openai_compatible') {
        if (baseUrl.trim()) {
          nextConfig.base_url = baseUrl.trim()
        } else {
          delete nextConfig.base_url
        }
      }
      return api.updateAccount(account.id, {
        name: trimmedName,
        engine: account.engine,
        auth_method: account.auth_method,
        config: nextConfig,
        enabled,
        max_concurrency: Math.max(1, Math.min(100, Number(concurrency) || 1)),
        group_name: group.trim() || undefined,
      })
    },
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['accounts'] }),
        queryClient.invalidateQueries({ queryKey: ['account-details', account.id] }),
        queryClient.invalidateQueries({ queryKey: ['application-details'] }),
        queryClient.invalidateQueries({ queryKey: ['allowed-accounts'] }),
      ])
      toast.success('Account updated')
      onOpenChange(false)
    },
    onError: (err) => {
      const msg = err instanceof Error ? err.message : 'Could not update account.'
      setError(msg)
      toast.error(msg)
    },
  })

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    save.mutate()
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!save.isPending) onOpenChange(next)
      }}
      title={`Edit ${account.name}`}
      description="Update the display name, group, concurrency limit, or availability."
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button type="submit" form="edit-account-form" variant="primary" loading={save.isPending}>
            Save changes
          </Button>
        </>
      }
    >
      <form id="edit-account-form" className="g-stack" onSubmit={handleSubmit}>
        {error && (
          <ErrorCard
            title="Could not save changes"
            error={error}
            onRetry={() => {
              if (save.isPending) return
              setError(null)
              save.mutate()
            }}
          />
        )}

        <Field label="Name" htmlFor="edit-account-name" required>
          <TextInput
            id="edit-account-name"
            required
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Account name"
          />
        </Field>

        <Field label="Group" htmlFor="edit-account-group" hint="Optional label for organizing accounts.">
          <TextInput
            id="edit-account-group"
            value={group}
            onChange={(e) => setGroup(e.target.value)}
            placeholder="e.g. production"
          />
        </Field>

        <Field
          label="Concurrency"
          htmlFor="edit-account-concurrency"
          hint="How many tasks may run at once on this account."
        >
          <TextInput
            id="edit-account-concurrency"
            type="number"
            min={1}
            max={100}
            value={concurrency}
            onChange={(e) => setConcurrency(e.target.value)}
          />
        </Field>

        {(account.engine === 'ollama' || account.engine === 'openai_compatible') && (
          <Field
            label="Endpoint URL"
            htmlFor="edit-account-url"
            hint="Optional custom base URL for this provider."
          >
            <TextInput
              id="edit-account-url"
              type="url"
              value={baseUrl}
              onChange={(e) => setBaseUrl(e.target.value)}
              placeholder={
                account.engine === 'ollama' ? 'http://localhost:11434' : 'https://api.example.com/v1'
              }
            />
          </Field>
        )}

        <Switch
          id="edit-account-enabled"
          checked={enabled}
          onCheckedChange={setEnabled}
          label="Account enabled"
          description="Turn off to pause routing requests to this account without removing it."
        />
      </form>
    </Sheet>
  )
}
