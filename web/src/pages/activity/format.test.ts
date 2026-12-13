import { describe, expect, it } from 'vitest'
import { extractErrorGuidance, extractErrorType } from './format'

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
