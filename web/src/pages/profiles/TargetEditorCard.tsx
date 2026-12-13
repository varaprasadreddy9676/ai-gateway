import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  GripVertical,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import { toast } from 'sonner'
import type { Account, Api, Target } from '../../api'
import {
  Button,
  Field,
  IconButton,
  ProviderMark,
  SegmentedControl,
  Select,
  Skeleton,
  Switch,
  TextInput,
  type SegmentedOption,
} from '../../components'
import { effectiveEngineCapabilities, missingCapabilities } from '../../lib/capabilities'
import { engineLabel, useEngineRegistry } from '../../lib/engines'

export const SUPPORTED_ENGINES = [
  'codex',
  'claude_code',
  'agy',
  'custom',
  'openai',
  'anthropic',
  'gemini',
  'ollama',
  'openai_compatible',
] as const

export interface TargetDraft extends Target {
  _key: string
}

export interface TargetEditorCardProps {
  index: number
  total: number
  target: TargetDraft
  accounts: Account[]
  accountsLoading: boolean
  requiredCapabilities?: string[]
  api: Api
  apiError?: string
  isDragging: boolean
  isDropTarget: boolean
  onDragStart: () => void
  onDragOver: () => void
  onDrop: () => void
  onDragEnd: () => void
  onMove: (delta: -1 | 1) => void
  onRemove: () => void
  onChange: (patch: Partial<TargetDraft>) => void
}

export function TargetEditorCard({
  index,
  total,
  target,
  accounts,
  accountsLoading,
  requiredCapabilities = [],
  api,
  apiError,
  isDragging,
  isDropTarget,
  onDragStart,
  onDragOver,
  onDrop,
  onDragEnd,
  onMove,
  onRemove,
  onChange,
}: TargetEditorCardProps) {
  const queryClient = useQueryClient()
  const [refreshing, setRefreshing] = useState(false)
  const { engines: registryEngines } = useEngineRegistry()

  const isCustomEngine = target.engine === 'custom'

  const engineOptions = [
    ...registryEngines.map((e) => ({
      value: e.name,
      label: e.display_name,
    })),
    ...(!registryEngines.some((e) => e.name === target.engine) && target.engine
      ? [{ value: target.engine, label: engineLabel(target.engine, registryEngines) }]
      : []),
  ]

  const modelsQuery = useQuery({
    queryKey: ['models', target.engine],
    queryFn: ({ signal }) => api.models(target.engine, signal),
    enabled: !isCustomEngine,
    retry: false,
  })

  const choices = isCustomEngine ? [] : (modelsQuery.data ?? [])
  const selectedModel = choices.find((m) => m.model === target.model)
  const isClaudeCode = target.engine === 'claude_code'
  const customMode = isCustomEngine || Boolean(target.allow_custom_model && isClaudeCode)

  const engineAccounts = accounts.filter((a) => a.engine === target.engine)
  const pinnedFallbackAccount =
    target.account_id && !engineAccounts.some((a) => a.id === target.account_id)
      ? accounts.find((a) => a.id === target.account_id)
      : undefined

  const healthyAccountExists = accounts.some(
    (a) =>
      a.engine === target.engine &&
      a.enabled &&
      ['up', 'healthy', 'connected'].includes(a.health.toLowerCase()) &&
      (!target.account_id || a.id === target.account_id),
  )

  const effortValues = selectedModel?.efforts?.length
    ? selectedModel.efforts
    : customMode
      ? ['low', 'medium', 'high', 'xhigh', 'max']
      : []

  const effortOptions: SegmentedOption<string>[] = effortValues.map((value) => ({
    value,
    label:
      selectedModel?.default_effort === value ? `${value} (default)` : value,
  }))

  const activeEffort =
    target.effort && effortValues.includes(target.effort)
      ? target.effort
      : selectedModel?.default_effort && effortValues.includes(selectedModel.default_effort)
        ? selectedModel.default_effort
        : effortValues[0] ?? ''

  const fastTier = selectedModel?.speeds?.find(
    (s) => s.id === 'fast' || s.id === 'priority',
  )
  const hasSpeedTier = Boolean(fastTier)

  function handleEngineChange(nextEngine: string) {
    const pinnedStillMatches =
      target.account_id &&
      accounts.some((a) => a.id === target.account_id && a.engine === nextEngine)
    onChange({
      engine: nextEngine,
      model: '',
      effort: '',
      speed: 'standard',
      allow_custom_model: false,
      account_id: pinnedStillMatches ? target.account_id : '',
    })
  }

  function handleModelSelect(nextModel: string) {
    const found = choices.find((c) => c.model === nextModel)
    const nextHasFast = Boolean(
      found?.speeds?.some((s) => s.id === 'fast' || s.id === 'priority'),
    )
    onChange({
      model: nextModel,
      effort: found?.default_effort || found?.efforts?.[0] || '',
      speed: nextHasFast ? target.speed ?? 'standard' : 'standard',
    })
  }

  async function handleRefreshModels() {
    const candidate = engineAccounts.find((a) => a.enabled) ?? engineAccounts[0]
    if (!candidate) return
    setRefreshing(true)
    try {
      await api.refreshAccountModels(candidate.id)
      toast.success(`Model refresh queued for ${candidate.name}`)
      await queryClient.invalidateQueries({ queryKey: ['account-models', candidate.id] })
      await queryClient.invalidateQueries({ queryKey: ['models', target.engine] })
      window.setTimeout(() => {
        void queryClient.invalidateQueries({ queryKey: ['models', target.engine] })
      }, 2200)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not queue model refresh')
    } finally {
      setRefreshing(false)
    }
  }

  const cardClasses = [
    'g-target-card',
    isDragging ? 'is-dragging' : '',
    isDropTarget ? 'is-drop-target' : '',
    apiError ? 'is-invalid' : '',
  ]
    .filter(Boolean)
    .join(' ')

  const targetCaps = effectiveEngineCapabilities(
    target.engine,
    registryEngines,
    selectedModel?.capabilities,
  )
  const missingTargetCaps = missingCapabilities(targetCaps, requiredCapabilities)

  const modelOptions = [
    ...(target.model && !selectedModel
      ? [{ value: target.model, label: `${target.model} (not in catalog)` }]
      : []),
    ...choices.map((m) => {
      const mCaps = effectiveEngineCapabilities(target.engine, registryEngines, m.capabilities)
      const mMissing = missingCapabilities(mCaps, requiredCapabilities)
      const baseLabel = m.label && m.label !== m.model ? `${m.label} · ${m.model}` : m.model
      return {
        value: m.model,
        disabled: mMissing.length > 0,
        label: mMissing.length > 0 ? `${baseLabel} (missing ${mMissing.join(', ')})` : baseLabel,
      }
    }),
  ]

  const accountOptions = [
    { value: '', label: 'Any eligible account' },
    ...engineAccounts.map((a) => ({
      value: a.id,
      label: `${a.name}${a.enabled ? '' : ' (disabled)'}`,
    })),
    ...(pinnedFallbackAccount
      ? [{ value: pinnedFallbackAccount.id, label: `${pinnedFallbackAccount.name} (other engine)` }]
      : []),
  ]

  return (
    <div
      className={cardClasses}
      draggable
      onDragStart={onDragStart}
      onDragOver={(e) => {
        e.preventDefault()
        onDragOver()
      }}
      onDrop={(e) => {
        e.preventDefault()
        onDrop()
      }}
      onDragEnd={onDragEnd}
    >
      <div className="g-target-head">
        <div className="g-target-title">
          <span className="g-drag-handle" aria-hidden="true" title="Drag to reorder">
            <GripVertical size={15} />
          </span>
          <ProviderMark engine={target.engine} size="sm" />
          <span>{index === 0 ? 'Primary target' : `Fallback ${index}`}</span>
        </div>

        <div className="g-target-controls">
          <IconButton
            aria-label={`Move target ${index + 1} up`}
            size="sm"
            variant="ghost"
            disabled={index === 0}
            onClick={() => onMove(-1)}
          >
            <ArrowUp size={14} />
          </IconButton>
          <IconButton
            aria-label={`Move target ${index + 1} down`}
            size="sm"
            variant="ghost"
            disabled={index === total - 1}
            onClick={() => onMove(1)}
          >
            <ArrowDown size={14} />
          </IconButton>
          <IconButton
            aria-label={`Remove target ${index + 1}`}
            size="sm"
            variant="danger"
            disabled={total <= 1}
            onClick={onRemove}
          >
            <Trash2 size={14} />
          </IconButton>
        </div>
      </div>

      <div className="g-target-grid">
        <Field label="Engine" htmlFor={`target-engine-${target._key}`}>
          <Select
            id={`target-engine-${target._key}`}
            label={`Target ${index + 1} engine`}
            value={target.engine}
            onChange={handleEngineChange}
            options={engineOptions}
          />
        </Field>

        <Field
          label="Account"
          htmlFor={`target-account-${target._key}`}
          hint="Choose a specific account, or leave unpinned to use any eligible account."
        >
          <Select
            id={`target-account-${target._key}`}
            label={`Target ${index + 1} account`}
            value={target.account_id ?? ''}
            onChange={(val) => onChange({ account_id: val })}
            options={accountOptions}
          />
        </Field>

        <div className="g-target-span-2">
          <Field
            label="Model"
            htmlFor={`target-model-${target._key}`}
            required
            hint={
              isCustomEngine
                ? 'Free-form model label passed as {model} when the custom CLI command uses that placeholder.'
                : selectedModel?.description || undefined
            }
          >
            {!isCustomEngine && modelsQuery.isLoading ? (
              <Skeleton height={38} />
            ) : choices.length > 0 && !customMode ? (
              <Select
                id={`target-model-${target._key}`}
                label={`Target ${index + 1} model`}
                value={target.model}
                placeholder="Select a model"
                onChange={handleModelSelect}
                options={modelOptions}
              />
            ) : (
              <TextInput
                id={`target-model-${target._key}`}
                value={target.model}
                onChange={(e) => onChange({ model: e.target.value })}
                placeholder={
                  isCustomEngine
                    ? 'e.g. my-agent or model label'
                    : isClaudeCode
                      ? 'e.g. sonnet, opus, or full model slug'
                      : 'Enter model slug'
                }
                autoComplete="off"
                invalid={!target.model.trim() || Boolean(apiError)}
              />
            )}
          </Field>
        </div>

        {isClaudeCode && (
          <div className="g-target-span-2">
            <Switch
              checked={Boolean(target.allow_custom_model)}
              onCheckedChange={(checked) => onChange({ allow_custom_model: checked })}
              label="Custom model name"
              description="Enter a full Claude Code model name outside the discovered catalog."
              id={`target-custom-model-${target._key}`}
            />
          </div>
        )}

        {!isCustomEngine && !modelsQuery.isLoading && choices.length === 0 && !customMode && (
          <div className="g-target-span-2 g-notice-inline is-warn">
            <span className="g-notice-lead">
              <AlertTriangle size={14} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
              <span>
                {engineAccounts.length > 0
                  ? `No model catalog for ${engineLabel(target.engine)} yet. Refresh models or enter a model name manually.`
                  : `No ${engineLabel(target.engine)} accounts connected yet. `}
                {engineAccounts.length === 0 && (
                  <Link to="/accounts" className="g-inline-link">
                    Connect an account
                  </Link>
                )}
              </span>
            </span>
            {engineAccounts.length > 0 && (
              <Button
                size="sm"
                variant="secondary"
                icon={<RefreshCw size={13} />}
                loading={refreshing}
                onClick={() => void handleRefreshModels()}
              >
                Refresh models
              </Button>
            )}
          </div>
        )}

        {effortOptions.length > 0 && (
          <div className="g-target-span-2">
            <Field label="Effort">
              <SegmentedControl
                ariaLabel={`Target ${index + 1} effort`}
                value={activeEffort}
                onChange={(val) => onChange({ effort: val })}
                options={effortOptions}
              />
            </Field>
          </div>
        )}

        {hasSpeedTier && (
          <div className="g-target-span-2">
            <Field
              label="Speed"
              hint={
                (target.speed ?? 'standard') === 'fast'
                  ? fastTier?.description || 'Faster responses with increased usage.'
                  : fastTier?.description
                    ? `Fast tier available: ${fastTier.description}`
                    : undefined
              }
            >
              <SegmentedControl<'standard' | 'fast'>
                ariaLabel={`Target ${index + 1} speed`}
                value={target.speed === 'fast' ? 'fast' : 'standard'}
                onChange={(val) => onChange({ speed: val })}
                options={[
                  { value: 'standard', label: 'Standard' },
                  { value: 'fast', label: 'Fast' },
                ]}
              />
            </Field>
          </div>
        )}
      </div>

      {missingTargetCaps.length > 0 && (
        <div className="g-notice-inline is-warn">
          <span className="g-notice-lead">
            <AlertTriangle size={14} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
            <span>
              Missing required capabilities for {target.engine}:{' '}
              <strong>{missingTargetCaps.join(', ')}</strong>
            </span>
          </span>
        </div>
      )}

      {!accountsLoading && !healthyAccountExists && (
        <div className="g-notice-inline is-warn">
          <span className="g-notice-lead">
            <AlertTriangle size={14} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
            <span>
              No healthy {engineLabel(target.engine)} account is currently available for this target.
            </span>
          </span>
        </div>
      )}

      {apiError && (
        <p className="g-field-error" role="alert">
          {apiError}
        </p>
      )}
    </div>
  )
}
