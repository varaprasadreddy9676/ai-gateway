import { describe, expect, it } from 'vitest'
import {
  cliApiKeyEnvHint,
  formatEngineVersion,
  isModelEngine,
  parseExtraHeadersJson,
} from './engines'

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

describe('Handoff 9 helpers', () => {
  it('resolves CLI API key env variables with config.api_key_env override', () => {
    expect(cliApiKeyEnvHint('codex')).toBe('OPENAI_API_KEY')
    expect(cliApiKeyEnvHint('claude_code')).toBe('ANTHROPIC_API_KEY')
    expect(cliApiKeyEnvHint('agy')).toBe('GEMINI_API_KEY')
    expect(cliApiKeyEnvHint('custom')).toBeNull()
    expect(cliApiKeyEnvHint('codex', { api_key_env: 'CUSTOM_OPENAI_KEY' })).toBe('CUSTOM_OPENAI_KEY')
    expect(cliApiKeyEnvHint('custom', { api_key_env: 'MY_AGENT_API_KEY' })).toBe('MY_AGENT_API_KEY')
  })

  it('identifies model engines from registry or fallback set', () => {
    expect(isModelEngine('openai')).toBe(true)
    expect(isModelEngine('openai_compatible')).toBe(true)
    expect(isModelEngine('codex')).toBe(false)
    expect(isModelEngine('custom')).toBe(false)
  })

  it('parses and validates extra_headers JSON objects', () => {
    expect(parseExtraHeadersJson('')).toBeUndefined()
    expect(parseExtraHeadersJson('{}')).toBeUndefined()
    expect(parseExtraHeadersJson('{"X-Custom":"value"}')).toEqual({ 'X-Custom': 'value' })
    expect(() => parseExtraHeadersJson('[]')).toThrow(/JSON object/)
    expect(() => parseExtraHeadersJson('{"X-Num": 42}')).toThrow(/string/)
  })
})
