import type { EngineCapabilities, EngineDescriptor, Profile } from '../api'

export const CAPABILITY_OPTIONS: { key: string; label: string }[] = [
  { key: 'structuredOutput', label: 'JSON' },
  { key: 'tools', label: 'Tools' },
  { key: 'vision', label: 'Vision' },
  { key: 'sessions', label: 'Sessions' },
  { key: 'workspaceWrite', label: 'Workspace write' },
  { key: 'reasoningEffort', label: 'Reasoning' },
  { key: 'speed', label: 'Fast speed' },
]

export function effectiveEngineCapabilities(
  engine: string,
  descriptors: EngineDescriptor[],
  override?: EngineCapabilities,
): EngineCapabilities {
  const base: EngineCapabilities = descriptors.find((d) => d.name === engine)?.capability_matrix ?? {
    structuredOutput: false,
    tools: false,
    vision: false,
    sessions: false,
    interactiveInput: false,
    workspaceWrite: false,
    reasoningEffort: false,
  }
  if (!override) return base
  return {
    ...base,
    ...override,
  }
}

export function missingCapabilities(
  caps: EngineCapabilities | undefined,
  required: string[] | undefined,
): string[] {
  if (!required || required.length === 0) return []
  if (!caps) return [...required]
  const missing: string[] = []
  for (const key of required) {
    const val = (caps as Record<string, unknown>)[key]
    if (!val) missing.push(key)
  }
  return missing
}

export function capabilityBadges(caps?: EngineCapabilities, contextWindow?: number | null): string[] {
  if (!caps) return []
  const badges: string[] = []
  if (caps.structuredOutput) badges.push('JSON')
  if (caps.tools) badges.push('Tools')
  if (caps.vision) badges.push('Vision')
  if (caps.sessions) badges.push('Sessions')
  const ctx = caps.maxContextTokens ?? contextWindow ?? 0
  if (ctx >= 100_000) badges.push('Long context')
  return badges
}

export function profileSupportsCapability(
  profile: Profile | undefined,
  descriptors: EngineDescriptor[],
  capabilityKey: string,
): boolean {
  if (!profile || !profile.targets?.length) return true
  return profile.targets.some((t) => {
    const caps = effectiveEngineCapabilities(t.engine, descriptors)
    return Boolean((caps as Record<string, unknown>)[capabilityKey])
  })
}
