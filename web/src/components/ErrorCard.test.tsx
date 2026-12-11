import { describe, expect, it } from 'vitest'
import { ApiError } from '../api'
import { render, screen } from '@testing-library/react'
import { ErrorCard } from './ErrorCard'
import { formatKeyRateLimit, parseRateLimitInput } from '../pages/apps/rateLimit'

describe('key rate limits & rate_limited errors', () => {
  it('validates and formats key rate limits', () => {
    expect(parseRateLimitInput('')).toEqual({ valid: true, value: 0 })
    expect(parseRateLimitInput('0')).toEqual({ valid: true, value: 0 })
    expect(parseRateLimitInput('60')).toEqual({ valid: true, value: 60 })
    expect(parseRateLimitInput('1000000')).toEqual({ valid: true, value: 1_000_000 })
    expect(parseRateLimitInput('-1').valid).toBe(false)
    expect(parseRateLimitInput('1000001').valid).toBe(false)
    expect(parseRateLimitInput('12.5').valid).toBe(false)

    expect(formatKeyRateLimit(0)).toBe('unlimited')
    expect(formatKeyRateLimit(undefined)).toBe('unlimited')
    expect(formatKeyRateLimit(60)).toBe('60/min')
  })

  it('shows rate_limited limit, window, and retry details in ErrorCard', () => {
    render(
      <ErrorCard
        error={
          new ApiError('application key rate limit exceeded', 429, 'rate_limited', 'req-429', {
            limit: 60,
            window: '1m',
            retry_after_seconds: 12,
          })
        }
      />,
    )
    expect(
      screen.getByText(/application key rate limit exceeded \(limit 60 \/ 1m · retry in 12s\)/),
    ).toBeTruthy()
  })
})
