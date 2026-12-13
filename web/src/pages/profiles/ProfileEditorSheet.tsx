import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { toast } from 'sonner'
import type { Account, Api, Profile } from '../../api'
import { CAPABILITY_OPTIONS, effectiveEngineCapabilities, missingCapabilities } from '../../lib/capabilities'
import { useEngineRegistry } from '../../lib/engines'
import {
  Button,
  ConfirmDialog,
  ErrorCard,
  Field,
  SegmentedControl,
  Select,
  Sheet,
  TextInput,
} from '../../components'
import {
  normalizeSandboxValue,
  parseAllowedToolsInput,
  SANDBOX_OPTIONS,
  type SandboxValue,
} from './policy'
import { parseProfileApiError, type ParsedProfileApiErrors } from './profileErrors'
import { TargetEditorCard, type TargetDraft } from './TargetEditorCard'

export interface ProfileEditorSheetProps {
  mode: Profile | 'new' | null
  accounts: Account[]
  accountsLoading: boolean
  api: Api
  onClose: () => void
}

type ProfileKind = 'agent' | 'model'

interface EditorState {
  name: string
  kind: ProfileKind
  timeoutS: string
  capability: string
  requiredCapabilities: string[]
  defaultsText: string
  sandbox: SandboxValue
  allowedToolsText: string
  targets: TargetDraft[]
}

let nextKeyCounter = 1
function makeTargetKey(): string {
  nextKeyCounter += 1
  return `t-${nextKeyCounter}`
}

function normalizeKind(kind?: string): ProfileKind {
  return kind?.toLowerCase() === 'agent' ? 'agent' : 'model'
}

function createInitialState(profile: Profile | null): EditorState {
  if (!profile) {
    return {
      name: '',
      kind: 'model',
      timeoutS: '600',
      capability: '',
      requiredCapabilities: [],
      defaultsText: '{}',
      sandbox: '',
      allowedToolsText: '',
      targets: [
        {
          _key: makeTargetKey(),
          engine: 'codex',
          model: '',
          account_id: '',
          effort: '',
          speed: 'standard',
          allow_custom_model: false,
        },
      ],
    }
  }

  return {
    name: profile.name,
    kind: normalizeKind(profile.kind),
    timeoutS: String(profile.timeout_s || 600),
    capability: profile.capability ?? '',
    requiredCapabilities: profile.required_capabilities ?? [],
    defaultsText: JSON.stringify(profile.defaults ?? {}, null, 2),
    sandbox: normalizeSandboxValue(profile.policy?.sandbox),
    allowedToolsText: (profile.policy?.allowed_tools ?? []).join(', '),
    targets:
      profile.targets.length > 0
        ? profile.targets.map((t) => ({
            _key: makeTargetKey(),
            engine: t.engine,
            model: t.model,
            account_id: t.account_id ?? '',
            effort: t.effort ?? '',
            speed: t.speed === 'fast' ? 'fast' : 'standard',
            allow_custom_model: Boolean(t.allow_custom_model),
          }))
        : [
            {
              _key: makeTargetKey(),
              engine: 'codex',
              model: '',
              account_id: '',
              effort: '',
              speed: 'standard',
              allow_custom_model: false,
            },
          ],
  }
}

export function ProfileEditorSheet({
  mode,
  accounts,
  accountsLoading,
  api,
  onClose,
}: ProfileEditorSheetProps) {
  const queryClient = useQueryClient()
  const open = mode !== null
  const existingProfile = mode && mode !== 'new' ? mode : null

  const [draft, setDraft] = useState<EditorState>(() => createInitialState(null))
  const [isDirty, setIsDirty] = useState(false)
  const [policyDirty, setPolicyDirty] = useState(false)
  const [discardOpen, setDiscardOpen] = useState(false)
  const [dragIndex, setDragIndex] = useState<number | null>(null)
  const [dropIndex, setDropIndex] = useState<number | null>(null)
  const [apiErrors, setApiErrors] = useState<ParsedProfileApiErrors>({ targetErrors: {} })

  useEffect(() => {
    if (mode !== null) {
      setDraft(createInitialState(mode === 'new' ? null : mode))
      setIsDirty(false)
      setPolicyDirty(false)
      setDiscardOpen(false)
      setDragIndex(null)
      setDropIndex(null)
      setApiErrors({ targetErrors: {} })
    }
  }, [mode])

  const parsedDefaults = useMemo(() => {
    try {
      const parsed = JSON.parse(draft.defaultsText || '{}') as unknown
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return { valid: false as const, error: 'Defaults must be a JSON object.' }
      }
      return { valid: true as const, value: parsed }
    } catch {
      return { valid: false as const, error: 'Defaults must be valid JSON.' }
    }
  }, [draft.defaultsText])

  const { engines: registryEngines } = useEngineRegistry()
  const timeoutNum = Number(draft.timeoutS)
  const timeoutValid =
    Number.isFinite(timeoutNum) && Number.isInteger(timeoutNum) && timeoutNum >= 1
  const capabilityTrimmed = draft.capability.trim()
  const capabilityValid =
    capabilityTrimmed === '' || /^[a-z0-9_-]{1,80}$/.test(capabilityTrimmed)

  const capabilityConflict = draft.requiredCapabilities.length > 0 && draft.targets.some((t) => {
    const caps = effectiveEngineCapabilities(t.engine, registryEngines)
    return missingCapabilities(caps, draft.requiredCapabilities).length > 0
  })

  const targetsValid =
    draft.targets.length > 0 &&
    draft.targets.every((t) => Boolean(t.engine) && t.model.trim().length > 0) &&
    !capabilityConflict

  const parsedTools = useMemo(
    () => parseAllowedToolsInput(draft.allowedToolsText),
    [draft.allowedToolsText],
  )
  const policyValid = !policyDirty || parsedTools.valid

  const isValid =
    draft.name.trim().length > 0 &&
    timeoutValid &&
    capabilityValid &&
    parsedDefaults.valid &&
    targetsValid &&
    policyValid

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (!parsedDefaults.valid) {
        throw new Error(parsedDefaults.error)
      }
      if (policyDirty && !parsedTools.valid) {
        throw new Error(parsedTools.error)
      }
      const payload = {
        name: draft.name.trim(),
        kind: draft.kind,
        ...(capabilityTrimmed ? { capability: capabilityTrimmed } : {}),
        required_capabilities: draft.requiredCapabilities,
        timeout_s: timeoutNum,
        defaults: parsedDefaults.value,
        ...(policyDirty && parsedTools.valid
          ? {
              policy: {
                sandbox: draft.sandbox,
                allowed_tools: parsedTools.tools,
              },
            }
          : {}),
        targets: draft.targets.map((t) => ({
          engine: t.engine,
          model: t.model.trim(),
          ...(t.account_id ? { account_id: t.account_id } : {}),
          ...(t.effort ? { effort: t.effort } : {}),
          speed: t.speed === 'fast' ? ('fast' as const) : ('standard' as const),
          allow_custom_model: Boolean(t.allow_custom_model),
        })),
      }

      if (existingProfile) {
        return api.updateProfile(existingProfile.id, payload)
      }
      return api.createProfile(payload)
    },
    onSuccess: async (saved) => {
      await queryClient.invalidateQueries({ queryKey: ['profiles'] })
      setApiErrors({ targetErrors: {} })
      setIsDirty(false)
      toast.success(
        existingProfile
          ? `Updated profile "${saved.name}"`
          : `Created profile "${saved.name}"`,
      )
      onClose()
    },
    onError: (err) => {
      const parsed = parseProfileApiError(err)
      setApiErrors(parsed)
      toast.error(err instanceof Error ? err.message : 'Could not save profile')
    },
  })

  function updateDraft(patch: Partial<EditorState>) {
    setDraft((prev) => ({ ...prev, ...patch }))
    setIsDirty(true)
  }

  function updatePolicy(patch: { sandbox?: SandboxValue; allowedToolsText?: string }) {
    setDraft((prev) => ({ ...prev, ...patch }))
    setPolicyDirty(true)
    setIsDirty(true)
    setApiErrors((prev) => ({
      ...prev,
      sandboxError: patch.sandbox !== undefined ? undefined : prev.sandboxError,
      allowedToolsError: patch.allowedToolsText !== undefined ? undefined : prev.allowedToolsError,
      policyError: undefined,
    }))
  }

  function updateTarget(index: number, patch: Partial<TargetDraft>) {
    setDraft((prev) => ({
      ...prev,
      targets: prev.targets.map((t, idx) => (idx === index ? { ...t, ...patch } : t)),
    }))
    setIsDirty(true)
    setApiErrors((prev) => {
      if (!prev.targetErrors[index]) return prev
      const nextTargets = { ...prev.targetErrors }
      delete nextTargets[index]
      return { ...prev, targetErrors: nextTargets }
    })
  }

  function moveTarget(from: number, to: number) {
    if (from === to || to < 0 || to >= draft.targets.length) return
    setDraft((prev) => {
      const next = [...prev.targets]
      const [item] = next.splice(from, 1)
      next.splice(to, 0, item)
      return { ...prev, targets: next }
    })
    setIsDirty(true)
    setApiErrors((prev) => ({ ...prev, targetErrors: {} }))
  }

  function removeTarget(index: number) {
    if (draft.targets.length <= 1) return
    setDraft((prev) => ({
      ...prev,
      targets: prev.targets.filter((_, idx) => idx !== index),
    }))
    setIsDirty(true)
    setApiErrors((prev) => ({ ...prev, targetErrors: {} }))
  }

  function addFallbackTarget() {
    const defaultEngine =
      accounts.find((a) => a.enabled)?.engine ?? draft.targets[0]?.engine ?? 'codex'
    setDraft((prev) => ({
      ...prev,
      targets: [
        ...prev.targets,
        {
          _key: makeTargetKey(),
          engine: defaultEngine,
          model: '',
          account_id: '',
          effort: '',
          speed: 'standard',
          allow_custom_model: false,
        },
      ],
    }))
    setIsDirty(true)
  }

  function requestClose() {
    if (saveMutation.isPending) return
    if (isDirty) {
      setDiscardOpen(true)
      return
    }
    onClose()
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!isValid || saveMutation.isPending) return
    setApiErrors({ targetErrors: {} })
    saveMutation.mutate()
  }

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) requestClose()
        }}
        wide
        title={existingProfile ? `Edit ${existingProfile.name}` : 'New profile'}
        description="Choose ordered model targets. If the primary target is busy or down, the gateway tries fallbacks in order."
        footer={
          <>
            <span className="g-field-hint" style={{ marginRight: 'auto' }}>
              {isDirty ? 'Unsaved changes' : ''}
            </span>
            <Button
              variant="ghost"
              disabled={saveMutation.isPending}
              onClick={requestClose}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              form="profile-editor-form"
              variant="primary"
              loading={saveMutation.isPending}
              disabled={!isValid || saveMutation.isPending}
            >
              Save profile
            </Button>
          </>
        }
      >
        <form id="profile-editor-form" className="g-form-stack" onSubmit={handleSubmit}>
          {apiErrors.formError && (
            <ErrorCard
              title="Could not save profile"
              error={apiErrors.formError}
              onRetry={() => {
                if (!isValid || saveMutation.isPending) return
                setApiErrors({ targetErrors: {} })
                saveMutation.mutate()
              }}
            />
          )}

          <Field
            label="Profile name"
            htmlFor="profile-name"
            required
            error={apiErrors.nameError}
            hint="Apps pass this name as the model or profile field."
          >
            <TextInput
              id="profile-name"
              value={draft.name}
              onChange={(e) => updateDraft({ name: e.target.value })}
              placeholder="e.g. chat-fast, code-agent"
              autoFocus
              required
              invalid={Boolean(apiErrors.nameError)}
            />
          </Field>

          <div className="g-form-row">
            <Field label="Kind">
              <SegmentedControl<ProfileKind>
                ariaLabel="Profile kind"
                value={draft.kind}
                onChange={(val) => updateDraft({ kind: val })}
                options={[
                  { value: 'agent', label: 'Agent' },
                  { value: 'model', label: 'Model' },
                ]}
              />
            </Field>

            <Field
              label="Timeout (seconds)"
              htmlFor="profile-timeout"
              required
              error={
                apiErrors.timeoutError ??
                (!timeoutValid ? 'Enter a whole number of at least 1 second.' : undefined)
              }
            >
              <TextInput
                id="profile-timeout"
                type="number"
                min={1}
                step={1}
                value={draft.timeoutS}
                onChange={(e) => updateDraft({ timeoutS: e.target.value })}
                invalid={Boolean(apiErrors.timeoutError) || !timeoutValid}
                required
              />
            </Field>
          </div>

          <div className="g-form-stack" style={{ gap: 'var(--space-3)' }}>
            <div className="g-toolbar">
              <div>
                <h3 className="g-field-label">Targets</h3>
                <p className="g-field-hint">
                  Drag cards or use the arrow buttons to set fallback order. To use a specific
                  fallback account, add a target and choose that account below.
                </p>
              </div>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                icon={<Plus size={14} />}
                onClick={addFallbackTarget}
              >
                Add fallback target
              </Button>
            </div>

            <div className="g-target-list">
              {draft.targets.map((target, idx) => (
                <TargetEditorCard
                  key={target._key}
                  index={idx}
                  total={draft.targets.length}
                  target={target}
                  accounts={accounts}
                  accountsLoading={accountsLoading}
                  requiredCapabilities={draft.requiredCapabilities}
                  api={api}
                  apiError={apiErrors.targetErrors[idx]}
                  isDragging={dragIndex === idx}
                  isDropTarget={dropIndex === idx && dragIndex !== null && dragIndex !== idx}
                  onDragStart={() => setDragIndex(idx)}
                  onDragOver={() => setDropIndex(idx)}
                  onDrop={() => {
                    if (dragIndex !== null && dragIndex !== idx) {
                      moveTarget(dragIndex, idx)
                    }
                    setDragIndex(null)
                    setDropIndex(null)
                  }}
                  onDragEnd={() => {
                    setDragIndex(null)
                    setDropIndex(null)
                  }}
                  onMove={(delta) => moveTarget(idx, idx + delta)}
                  onRemove={() => removeTarget(idx)}
                  onChange={(patch) => updateTarget(idx, patch)}
                />
              ))}
            </div>
            <Field
              label="Required capabilities"
              hint="Targets missing selected capabilities will be blocked before saving and omitted from routing."
            >
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-2)' }}>
                {CAPABILITY_OPTIONS.map((cap) => {
                  const selected = draft.requiredCapabilities.includes(cap.key)
                  return (
                    <button
                      key={cap.key}
                      type="button"
                      aria-pressed={selected}
                      className={`g-chip${selected ? ' is-active' : ''}`}
                      onClick={() =>
                        updateDraft({
                          requiredCapabilities: selected
                            ? draft.requiredCapabilities.filter((x) => x !== cap.key)
                            : [...draft.requiredCapabilities, cap.key],
                        })
                      }
                    >
                      {cap.label}
                    </button>
                  )
                })}
              </div>
            </Field>
          </div>

          <div className="g-form-stack" style={{ gap: 'var(--space-3)' }}>
            <div>
              <h3 className="g-field-label">Policy</h3>
              <p className="g-field-hint">
                Optional agent execution rules inside the container. Leaving this section untouched keeps the existing stored policy.
              </p>
            </div>

            {apiErrors.policyError && (
              <p className="g-field-error" role="alert">
                {apiErrors.policyError}
              </p>
            )}

            <div className="g-form-row">
              <Field
                label="Sandbox"
                htmlFor="profile-sandbox"
                error={apiErrors.sandboxError}
                hint="Codex sandbox inside the task container. The container is the isolation boundary; narrower modes may break agents that need to write."
              >
                <Select
                  id="profile-sandbox"
                  label="Sandbox"
                  value={draft.sandbox || '__default__'}
                  onChange={(val) =>
                    updatePolicy({
                      sandbox: normalizeSandboxValue(val === '__default__' ? '' : val),
                    })
                  }
                  options={SANDBOX_OPTIONS}
                />
              </Field>

              <Field
                label="Allowed tools"
                htmlFor="profile-allowed-tools"
                error={
                  apiErrors.allowedToolsError ??
                  (policyDirty && !parsedTools.valid ? parsedTools.error : undefined)
                }
                hint="Comma-separated tool allowlist for Claude Code (leave empty for default). Widening this list gives the model more power inside the container."
              >
                <TextInput
                  id="profile-allowed-tools"
                  value={draft.allowedToolsText}
                  onChange={(e) => updatePolicy({ allowedToolsText: e.target.value })}
                  placeholder="Read, Glob, Grep"
                  invalid={
                    Boolean(apiErrors.allowedToolsError) ||
                    (policyDirty && !parsedTools.valid)
                  }
                />
              </Field>
            </div>
          </div>

          <details className="g-advanced-box">
            <summary>Advanced settings</summary>
            <div className="g-advanced-body">
              <Field
                label="Capability tag"
                htmlFor="profile-capability"
                error={
                  apiErrors.capabilityError ??
                  (!capabilityValid
                    ? 'Use lowercase letters, numbers, hyphens, or underscores.'
                    : undefined)
                }
                hint="Optional metadata tag (e.g. chat, agent, embeddings)."
              >
                <TextInput
                  id="profile-capability"
                  value={draft.capability}
                  onChange={(e) => updateDraft({ capability: e.target.value })}
                  placeholder="Optional"
                  invalid={Boolean(apiErrors.capabilityError) || !capabilityValid}
                />
              </Field>

              <Field
                label="Default parameters (JSON)"
                htmlFor="profile-defaults"
                error={
                  apiErrors.defaultsError ??
                  (!parsedDefaults.valid ? parsedDefaults.error : undefined)
                }
              >
                <textarea
                  id="profile-defaults"
                  className="g-textarea is-mono"
                  spellCheck={false}
                  rows={4}
                  value={draft.defaultsText}
                  onChange={(e) => updateDraft({ defaultsText: e.target.value })}
                />
              </Field>
            </div>
          </details>
        </form>
      </Sheet>

      <ConfirmDialog
        open={discardOpen}
        onOpenChange={setDiscardOpen}
        title="Discard profile changes?"
        description="You have unsaved changes in this profile. Closing now will discard them."
        confirmLabel="Discard changes"
        tone="danger"
        onConfirm={() => {
          setDiscardOpen(false)
          setIsDirty(false)
          onClose()
        }}
      />
    </>
  )
}
