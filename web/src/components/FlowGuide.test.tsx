import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { FlowGuide } from './FlowGuide'

vi.mock('@tanstack/react-router', () => ({
  Link: ({
    to,
    children,
    className,
    'aria-current': ariaCurrent,
  }: {
    to: string
    children: ReactNode
    className?: string
    'aria-current'?: 'page' | 'step' | 'location' | 'date' | 'time' | boolean
  }) => (
    <a href={to} className={className} aria-current={ariaCurrent}>
      {children}
    </a>
  ),
}))

describe('FlowGuide', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  afterEach(() => {
    cleanup()
  })

  it('highlights the active step, displays counts, and persists collapse state', async () => {
    const user = userEvent.setup()
    render(
      <FlowGuide
        active="accounts"
        counts={{ accounts: 3, profiles: 2, apps: 4 }}
      />,
    )

    expect(
      screen.getByRole('region', { name: 'How Accounts, Profiles, and Apps fit together' }),
    ).toBeTruthy()

    const accountsLink = screen.getByRole('link', { name: /Accounts/ })
    expect(accountsLink.getAttribute('aria-current')).toBe('page')
    expect(accountsLink.textContent).toContain('3')

    await user.click(screen.getByRole('button', { name: 'Hide guide' }))
    expect(screen.getByRole('button', { name: 'Show guide' })).toBeTruthy()
    expect(window.localStorage.getItem('gw.flow_guide.collapsed')).toBe('1')

    await user.click(screen.getByRole('button', { name: 'Show guide' }))
    expect(screen.getByRole('button', { name: 'Hide guide' })).toBeTruthy()
    expect(window.localStorage.getItem('gw.flow_guide.collapsed')).toBe('0')
  })
})
