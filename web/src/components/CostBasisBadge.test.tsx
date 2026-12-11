import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { CostBasisBadge, formatNullableCost } from './CostBasisBadge'

describe('formatNullableCost', () => {
  it('never shows $0 when cost is null or undefined', () => {
    expect(formatNullableCost(null, null)).toBe('—')
    expect(formatNullableCost(undefined, undefined)).toBe('—')
    expect(formatNullableCost(Number.NaN, undefined)).toBe('—')
    expect(formatNullableCost(-100, undefined)).toBe('—')
  })

  it('formats positive micros and USD cleanly', () => {
    expect(formatNullableCost(1250000, null)).toBe('$1.25')
    expect(formatNullableCost(0, null)).toBe('$0.00')
    expect(formatNullableCost(null, 0.0042)).toBe('$0.0042')
  })
})

describe('CostBasisBadge', () => {
  it('renders clear labels per cost basis', () => {
    render(
      <div>
        <CostBasisBadge basis="provider_reported" />
        <CostBasisBadge basis="computed" />
        <CostBasisBadge basis="subscription" />
        <CostBasisBadge basis="unknown" />
      </div>,
    )
    expect(screen.getByText('provider reported')).toBeTruthy()
    expect(screen.getByText('computed')).toBeTruthy()
    expect(screen.getByText('subscription / not metered')).toBeTruthy()
    expect(screen.getByText('unknown')).toBeTruthy()
  })
})
