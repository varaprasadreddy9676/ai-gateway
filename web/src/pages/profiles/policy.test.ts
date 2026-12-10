import { describe, expect, it } from 'vitest'
import { formatPolicySummary, normalizeSandboxValue, parseAllowedToolsInput } from './policy'

describe('profile policy helpers', () => {
  it('validates allowed tools lists', () => {
    expect(parseAllowedToolsInput('')).toEqual({ valid: true, tools: [] })
    expect(parseAllowedToolsInput('  ')).toEqual({ valid: true, tools: [] })
    expect(parseAllowedToolsInput('Read, Glob, Grep')).toEqual({
      valid: true,
      tools: ['Read', 'Glob', 'Grep'],
    })

    expect(parseAllowedToolsInput('Read, , Grep')).toEqual({
      valid: false,
      error: 'Each tool name must be 1–64 characters.',
    })
    expect(parseAllowedToolsInput('Read, Read')).toEqual({
      valid: false,
      error: 'Duplicate tool "Read".',
    })
    expect(parseAllowedToolsInput('x'.repeat(65))).toEqual({
      valid: false,
      error: 'Each tool name must be 1–64 characters.',
    })
    const thirtyThree = Array.from({ length: 33 }, (_, i) => `Tool${i + 1}`).join(', ')
    expect(parseAllowedToolsInput(thirtyThree)).toEqual({
      valid: false,
      error: 'At most 32 tools may be allowed.',
    })
  })

  it('normalizes sandbox values cleanly', () => {
    expect(normalizeSandboxValue('read-only')).toBe('read-only')
    expect(normalizeSandboxValue('workspace-write')).toBe('workspace-write')
    expect(normalizeSandboxValue('danger-full-access')).toBe('danger-full-access')
    expect(normalizeSandboxValue('wide-open')).toBe('')
    expect(normalizeSandboxValue(undefined)).toBe('')
  })

  it('formats policy summaries for cards', () => {
    expect(
      formatPolicySummary({ sandbox: 'read-only', allowed_tools: ['Read', 'Glob', 'Grep'] }),
    ).toBe('read-only · Read, Glob, Grep')
    expect(formatPolicySummary({ sandbox: 'workspace-write' })).toBe('workspace-write')
    expect(formatPolicySummary({ allowed_tools: ['Read'] })).toBe('Read')
    expect(formatPolicySummary({})).toBeNull()
    expect(formatPolicySummary(undefined)).toBeNull()
  })
})
