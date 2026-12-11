import { useMemo, useState, type ReactNode } from 'react'
import { Code2, SlidersHorizontal } from 'lucide-react'
import { Field } from './Field'
import { SegmentedControl } from './SegmentedControl'
import { Select } from './Select'
import { Switch } from './Switch'
import { TextInput } from './TextInput'

type JsonSchemaProperty = {
  type?: string
  enum?: string[]
  default?: unknown
  description?: string
  items?: { type?: string }
}

type JsonSchema = {
  type?: string
  required?: string[]
  properties?: Record<string, JsonSchemaProperty>
}

const DEFAULT_SENTINEL = '__schema_default__'

const FIELD_DESCRIPTIONS: Record<string, string> = {
  command: 'Argv array executed inside the container (never run through a shell).',
  input: 'stdin (default) or arg.',
  output: 'text (default), json, or jsonl.',
  text_path: 'Dotted JSON path to the answer text.',
  delta_path: 'Dotted path to streaming delta text in JSONL output.',
  session_id_path: 'Dotted path to a conversation ID for resume.',
  resume_command: 'Argv for follow-up turns containing {session_id}.',
  usage_input_path: 'Dotted path to input token count.',
  usage_output_path: 'Dotted path to output token count.',
  env: 'Extra environment variables JSON object ({state} expands to /state).',
  api_key_env: 'Environment variable name holding the API key (when auth is api_key).',
  state_paths: 'Relative auth/config file paths copied between volume and run.',
  network: 'none (default) or agent network.',
  auth_exit_codes: 'Exit codes treated as auth failure/cooldown (comma-separated integers).',
  rate_limit_exit_codes: 'Exit codes treated as rate limit/cooldown (comma-separated integers).',
  login_command: 'Interactive login argv for subscription sign-in.',
  logout_command: 'Sign-out argv run when removing credentials.',
  health_command: 'Health probe argv run on Test connection.',
  version_command: 'Version command argv captured as engine version.',
  version_regex: 'Regex capture group for extracting version string.',
  interactive: 'Keep stdin open so the CLI can emit question events and read replies.',
  events: 'JSON map of event types (message, delta, reasoning, question, tool_call, tool_result, usage).',
}

function prettyFieldLabel(key: string, required: boolean): string {
  const words = key.replaceAll('_', ' ')
  const titled = words.charAt(0).toUpperCase() + words.slice(1)
  return required ? `${titled}` : titled
}

export interface SchemaConfigEditorProps {
  schema?: Record<string, unknown>
  value: string
  onChange: (nextJsonText: string) => void
  textareaId: string
  jsonLabel?: string
  hint?: ReactNode
  templateAction?: ReactNode
}

export function SchemaConfigEditor({
  schema,
  value,
  onChange,
  textareaId,
  jsonLabel = 'Configuration (JSON)',
  hint,
  templateAction,
}: SchemaConfigEditorProps) {
  const parsedSchema = (schema ?? {}) as JsonSchema
  const properties = parsedSchema.properties
  const hasSchema = Boolean(properties && Object.keys(properties).length > 0)
  const requiredSet = new Set(parsedSchema.required ?? [])

  const parsedObject = useMemo(() => {
    try {
      const parsed = JSON.parse(value.trim() || '{}') as unknown
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return null
      }
      return parsed as Record<string, unknown>
    } catch {
      return null
    }
  }, [value])

  const [mode, setMode] = useState<'form' | 'json'>(() => (hasSchema ? 'form' : 'json'))
  const effectiveMode = hasSchema && parsedObject !== null ? mode : 'json'

  function patchField(key: string, nextVal: unknown) {
    const base: Record<string, unknown> = { ...(parsedObject ?? {}) }
    if (
      nextVal === undefined ||
      nextVal === '' ||
      (Array.isArray(nextVal) && nextVal.length === 0)
    ) {
      delete base[key]
    } else {
      base[key] = nextVal
    }
    onChange(JSON.stringify(base, null, 2))
  }

  return (
    <div className="g-stack-sm">
      <div className="g-row-between" style={{ gap: 'var(--space-2)' }}>
        <span className="g-field-label" style={{ margin: 0 }}>
          Configuration
        </span>
        <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
          {templateAction}
          {hasSchema && (
            <SegmentedControl<'form' | 'json'>
              ariaLabel="Configuration editor mode"
              value={effectiveMode}
              onChange={(next) => {
                if (parsedObject !== null) setMode(next)
              }}
              options={[
                { value: 'form', label: 'Form', icon: <SlidersHorizontal size={12} /> },
                { value: 'json', label: 'JSON', icon: <Code2 size={12} /> },
              ]}
            />
          )}
        </div>
      </div>

      {effectiveMode === 'form' && properties && parsedObject ? (
        <div
          className="g-stack-sm"
          style={{
            padding: 'var(--space-3)',
            borderRadius: 'var(--radius-md)',
            border: '1px solid var(--border)',
            background: 'var(--surface-2)',
          }}
        >
          {Object.entries(properties).map(([key, prop]) => {
            const val = parsedObject[key]
            const isReq = requiredSet.has(key)
            const fieldId = `${textareaId}-${key}`
            const fieldHint = prop.description || FIELD_DESCRIPTIONS[key]
            const labelText = prettyFieldLabel(key, isReq)

            if (prop.type === 'boolean') {
              return (
                <Switch
                  key={key}
                  id={fieldId}
                  checked={typeof val === 'boolean' ? val : Boolean(prop.default)}
                  onCheckedChange={(checked) => patchField(key, checked)}
                  label={labelText}
                  description={fieldHint}
                />
              )
            }

            if (prop.type === 'string' && Array.isArray(prop.enum) && prop.enum.length > 0) {
              const strVal = typeof val === 'string' && val ? val : DEFAULT_SENTINEL
              return (
                <Field key={key} label={labelText} htmlFor={fieldId} required={isReq} hint={fieldHint}>
                  <Select
                    id={fieldId}
                    label={labelText}
                    value={strVal}
                    onChange={(next) => patchField(key, next === DEFAULT_SENTINEL ? undefined : next)}
                    options={[
                      {
                        value: DEFAULT_SENTINEL,
                        label: prop.default ? `Default (${String(prop.default)})` : 'Default',
                      },
                      ...prop.enum.map((opt) => ({ value: opt, label: opt })),
                    ]}
                  />
                </Field>
              )
            }

            if (prop.type === 'integer' || prop.type === 'number') {
              return (
                <Field key={key} label={labelText} htmlFor={fieldId} required={isReq} hint={fieldHint}>
                  <TextInput
                    id={fieldId}
                    type="number"
                    value={typeof val === 'number' ? String(val) : ''}
                    onChange={(e) => {
                      const raw = e.target.value.trim()
                      if (!raw) patchField(key, undefined)
                      else {
                        const n = Number(raw)
                        if (Number.isFinite(n)) patchField(key, n)
                      }
                    }}
                  />
                </Field>
              )
            }

            if (prop.type === 'array') {
              const isIntItems = prop.items?.type === 'integer'
              const textVal = Array.isArray(val) ? val.join(', ') : ''
              return (
                <Field key={key} label={labelText} htmlFor={fieldId} required={isReq} hint={fieldHint}>
                  <TextInput
                    id={fieldId}
                    value={textVal}
                    placeholder={
                      key === 'command'
                        ? 'my-agent, run, --json'
                        : isIntItems
                          ? '3, 4'
                          : 'Comma-separated items'
                    }
                    onChange={(e) => {
                      const raw = e.target.value
                      if (!raw.trim()) {
                        patchField(key, undefined)
                        return
                      }
                      const parts = raw
                        .split(',')
                        .map((s) => s.trim())
                        .filter(Boolean)
                      if (isIntItems) {
                        const nums = parts.map((p) => Number(p)).filter((n) => Number.isInteger(n))
                        patchField(key, nums)
                      } else {
                        patchField(key, parts)
                      }
                    }}
                  />
                </Field>
              )
            }

            if (prop.type === 'object') {
              const objText =
                val && typeof val === 'object' ? JSON.stringify(val, null, 2) : ''
              return (
                <Field key={key} label={labelText} htmlFor={fieldId} required={isReq} hint={fieldHint}>
                  <textarea
                    id={fieldId}
                    className="g-textarea is-mono"
                    rows={3}
                    spellCheck={false}
                    placeholder="{}"
                    value={objText}
                    onChange={(e) => {
                      const raw = e.target.value.trim()
                      if (!raw) {
                        patchField(key, undefined)
                        return
                      }
                      try {
                        const parsed = JSON.parse(raw) as unknown
                        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
                          patchField(key, parsed)
                        }
                      } catch {
                        // Keep typing in JSON mode if partial JSON needed
                      }
                    }}
                  />
                </Field>
              )
            }

            return (
              <Field key={key} label={labelText} htmlFor={fieldId} required={isReq} hint={fieldHint}>
                <TextInput
                  id={fieldId}
                  value={typeof val === 'string' ? val : ''}
                  placeholder={prop.default ? String(prop.default) : undefined}
                  onChange={(e) => patchField(key, e.target.value)}
                />
              </Field>
            )
          })}
        </div>
      ) : (
        <Field label={jsonLabel} htmlFor={textareaId} hint={hint}>
          <textarea
            id={textareaId}
            className="g-textarea is-mono"
            rows={10}
            spellCheck={false}
            value={value}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      )}
    </div>
  )
}
