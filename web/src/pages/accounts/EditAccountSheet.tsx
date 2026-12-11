import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { Account } from '../../api'
import { Button, ErrorCard, Field, SchemaConfigEditor, Select, Sheet, Switch, TextInput } from '../../components'
import {
  CUSTOM_ENGINE_DOC_URL,
  CUSTOM_ENGINE_FIELDS_HINT,
  customEngineTemplate,
  useEngineRegistry,
} from '../../lib/engines'
import { useApi } from '../system/shared'

export interface EditAccountSheetProps {
  account: Account
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function EditAccountSheet({ account, open, onOpenChange }: EditAccountSheetProps) {
  const api = useApi()
  const queryClient = useQueryClient()
  const { engines: registryEngines } = useEngineRegistry()
  const descriptor = registryEngines.find((e) => e.name === account.engine)

  const [name, setName] = useState(account.name)
  const [group, setGroup] = useState(account.group_name ?? '')
  const [concurrency, setConcurrency] = useState(String(account.max_concurrency))
  const [enabled, setEnabled] = useState(account.enabled)
  const [baseUrl, setBaseUrl] = useState(
    typeof account.config?.base_url === 'string' ? account.config.base_url : '',
  )
  const [authMethod, setAuthMethod] = useState(account.auth_method)
  const [configText, setConfigText] = useState(prettyConfig(account.config))
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) return
    setName(account.name)
    setGroup(account.group_name ?? '')
    setConcurrency(String(account.max_concurrency))
    setEnabled(account.enabled)
    setBaseUrl(typeof account.config?.base_url === 'string' ? account.config.base_url : '')
    setAuthMethod(account.auth_method)
    setConfigText(prettyConfig(account.config))
    setError(null)
  }, [account, open])

  const save = useMutation({
    mutationFn: async () => {
      const trimmedName = name.trim()
      if (!trimmedName) {
        throw new Error('Account name is required.')
      }
      let nextConfig: Record<string, unknown>
      try {
        const parsed = JSON.parse(configText.trim() || '{}') as unknown
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          throw new Error('configuration must be a JSON object')
        }
        nextConfig = parsed as Record<string, unknown>
      } catch (err) {
        throw new Error(
          `Advanced configuration is not valid JSON: ${err instanceof Error ? err.message : String(err)}`,
        )
      }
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
        auth_method: authMethod,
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

        {authOptionsFor(account.engine).length > 1 && (
          <Field
            label="Authentication"
            htmlFor="edit-account-auth"
            hint="How this account authenticates with the provider."
          >
            <Select
              id="edit-account-auth"
              value={authMethod}
              onChange={setAuthMethod}
              options={authOptionsFor(account.engine)}
            />
          </Field>
        )}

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

        <SchemaConfigEditor
          schema={descriptor?.config_schema}
          value={configText}
          onChange={setConfigText}
          textareaId="edit-account-config"
          jsonLabel={
            account.engine === 'custom' ? 'Custom CLI configuration (JSON)' : 'Advanced configuration'
          }
          templateAction={
            account.engine === 'custom' ? (
              <button
                type="button"
                className="g-inline-link"
                style={{
                  border: 0,
                  background: 'transparent',
                  padding: 0,
                  fontSize: 'var(--text-xs)',
                  cursor: 'pointer',
                }}
                onClick={() => setConfigText(customEngineTemplate(authMethod))}
              >
                Load template
              </button>
            ) : undefined
          }
          hint={
            account.engine === 'custom' ? (
              <>
                {CUSTOM_ENGINE_FIELDS_HINT}{' '}
                <a
                  href={CUSTOM_ENGINE_DOC_URL}
                  target="_blank"
                  rel="noreferrer"
                  className="g-inline-link"
                >
                  Read CUSTOM-ENGINES.md
                </a>
              </>
            ) : (
              'JSON forwarded to the engine or Bifrost. Common keys: base_url, prompt_cache, memory_bytes, nano_cpus, fakecli_auth_failure.'
            )
          }
        />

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

function prettyConfig(config?: Record<string, unknown>): string {
  try {
    return JSON.stringify(config ?? {}, null, 2)
  } catch {
    return '{}'
  }
}

function authOptionsFor(engine: string): { value: string; label: string }[] {
  switch (engine) {
    case 'codex':
    case 'claude_code':
      return [
        { value: 'subscription', label: 'Subscription sign-in' },
        { value: 'api_key', label: 'API key' },
      ]
    case 'ollama':
    case 'openai_compatible':
      return [
        { value: 'none', label: 'No authentication' },
        { value: 'api_key', label: 'API key' },
      ]
    case 'custom':
      return [
        { value: 'subscription', label: 'CLI sign-in' },
        { value: 'api_key', label: 'API key' },
        { value: 'none', label: 'No authentication' },
      ]
    default:
      return [{ value: 'api_key', label: 'API key' }]
  }
}
