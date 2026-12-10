import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Select } from './Select'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('Base UI Select', () => {
  it('uses the selected label and notifies when an option changes', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <Select
        label="Engine filter"
        value="codex"
        onChange={onChange}
        options={[
          { value: 'codex', label: 'Codex' },
          { value: 'claude_code', label: 'Claude Code' },
        ]}
      />,
    )

    await user.click(screen.getByRole('combobox', { name: 'Engine filter' }))
    await user.click(await screen.findByRole('option', { name: 'Claude Code' }))

    expect(onChange).toHaveBeenCalledWith('claude_code')
  })
})
