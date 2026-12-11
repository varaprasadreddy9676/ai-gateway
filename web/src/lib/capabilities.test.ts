import { describe, expect, it } from 'vitest'
import { capabilityBadges, missingCapabilities, profileSupportsCapability } from './capabilities'
import type { EngineDescriptor, Profile } from '../api'

const descriptors: EngineDescriptor[] = [
  {
    name: 'codex',
    kind: 'agent',
    display_name: 'Codex',
    description: 'Codex CLI',
    capability_matrix: {
      structuredOutput: true,
      tools: true,
      vision: true,
      sessions: true,
      interactiveInput: true,
      workspaceWrite: true,
      reasoningEffort: true,
      maxContextTokens: 200000,
    },
  },
  {
    name: 'agy',
    kind: 'agent',
    display_name: 'Agy',
    description: 'Agy CLI',
    capability_matrix: {
      structuredOutput: false,
      tools: true,
      vision: false,
      sessions: true,
      interactiveInput: false,
      workspaceWrite: true,
      reasoningEffort: false,
    },
  },
]

describe('capabilities helpers', () => {
  it('computes missing capabilities and badges cleanly', () => {
    expect(missingCapabilities(descriptors[1].capability_matrix, ['structuredOutput', 'vision'])).toEqual([
      'structuredOutput',
      'vision',
    ])
    expect(missingCapabilities(descriptors[0].capability_matrix, ['structuredOutput', 'vision'])).toEqual([])
    expect(capabilityBadges(descriptors[0].capability_matrix)).toEqual([
      'JSON',
      'Tools',
      'Vision',
      'Sessions',
      'Long context',
    ])
  })

  it('checks profile capability support across targets', () => {
    const agyProfile: Profile = {
      id: 'p1',
      name: 'agy-p',
      kind: 'agent',
      defaults: {},
      timeout_s: 600,
      targets: [{ engine: 'agy', model: 'gemini' }],
    }
    expect(profileSupportsCapability(agyProfile, descriptors, 'vision')).toBe(false)
    expect(profileSupportsCapability(agyProfile, descriptors, 'tools')).toBe(true)
  })
})
