import { describe, expect, it } from 'vitest'
import {
  formatCachedTokens,
  formatCompactNumber,
  formatCostUsd,
  extractErrorGuidance,
  extractErrorType,
  formatDuration,
  formatSuccessRate,
  formatTokenPair,
} from './format'

describe('activity formatters', () => {
  it('formats success rate as percentage with one decimal', () => {
    expect(formatSuccessRate(0.975)).toBe('97.5%')
    expect(formatSuccessRate(1)).toBe('100.0%')
    expect(formatSuccessRate(0)).toBe('0.0%')
    expect(formatSuccessRate(null)).toBe('—')
  })

  it('formats USD cost with 2 decimals and 4 decimals under $0.01', () => {
    expect(formatCostUsd(12.4)).toBe('$12.40')
    expect(formatCostUsd(0)).toBe('$0.00')
    expect(formatCostUsd(0.0025)).toBe('$0.0025')
    expect(formatCostUsd(0.01)).toBe('$0.01')
    expect(formatCostUsd(undefined)).toBe('—')
  })

  it('formats compact tokens and cached read/write tokens', () => {
    expect(formatCompactNumber(984_000)).toBe('984k')
    expect(formatTokenPair(984_000, 61_000)).toBe('984k / 61k')
    expect(formatCachedTokens(720_000, 40_000)).toBe('720k / 40k')
    expect(formatCachedTokens(0, 0)).toBe('—')
    expect(formatCachedTokens(undefined, null)).toBe('—')
  })

  it('formats durations across ms and s ranges', () => {
    expect(formatDuration(450)).toBe('450 ms')
    expect(formatDuration(1502)).toBe('1.5 s')
    expect(formatDuration(null)).toBe('—')
  })
})

describe('typed task errors', () => {
  it('titles the error from error_code and explains the next step', () => {
    const error = { error_code: 'rate_limited', stage: 'engine_execution', retryable: true, retry_after_seconds: 60, recovery: 'Retry later.' }
    expect(extractErrorType(error)).toBe('rate_limited')
    expect(extractErrorGuidance(error)).toEqual([
      'Failed during engine execution.',
      'Gateway cooldown: retry in 60s. This is not a provider quota reset.',
      'Retry later.',
    ])
  })

  it('keeps older errors readable without invented guidance', () => {
    expect(extractErrorType({ type: 'worker_lost', message: 'x' })).toBe('worker_lost')
    expect(extractErrorGuidance({ message: 'x' })).toEqual([])
  })
})
