import { describe, expect, it } from 'vitest'
import { formatEngineVersion } from './engines'

describe('formatEngineVersion', () => {
  it('extracts a clean semver token from multi-line CLI output with warnings', () => {
    expect(formatEngineVersion('WARNING: proc something\ncodex-cli 0.175.0')).toBe('v0.175.0')
    expect(formatEngineVersion('WARNING: line 1\nWARNING: line 2\n  claude 2.1.42 (Claude Code) \n\n')).toBe(
      'v2.1.42',
    )
  })

  it('normalizes plain versions and v-prefixed versions', () => {
    expect(formatEngineVersion('0.175.0')).toBe('v0.175.0')
    expect(formatEngineVersion('v0.175.0')).toBe('v0.175.0')
    expect(formatEngineVersion('V1.2.3')).toBe('v1.2.3')
  })

  it('supports major.minor versions without patch', () => {
    expect(formatEngineVersion('agy 2.4')).toBe('v2.4')
  })

  it('returns null when missing or when no version token exists on the last non-empty line', () => {
    expect(formatEngineVersion(undefined)).toBeNull()
    expect(formatEngineVersion(null)).toBeNull()
    expect(formatEngineVersion('')).toBeNull()
    expect(formatEngineVersion('   \n  ')).toBeNull()
    expect(formatEngineVersion('WARNING: proc unavailable')).toBeNull()
  })
})
