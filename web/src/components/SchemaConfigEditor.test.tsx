import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { SchemaConfigEditor } from './SchemaConfigEditor'

afterEach(() => {
  cleanup()
})

describe('SchemaConfigEditor', () => {
  const schema = {
    type: 'object',
    required: ['command'],
    properties: {
      command: { type: 'array', items: { type: 'string' } },
      input: { type: 'string', enum: ['stdin', 'arg'], default: 'stdin' },
      interactive: { type: 'boolean', default: false },
    },
  }

  it('renders form fields from schema and emits JSON updates cleanly', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <SchemaConfigEditor
        schema={schema}
        value={JSON.stringify({ command: ['my-agent', 'run'], interactive: false })}
        onChange={onChange}
        textareaId="test-config"
      />,
    )

    expect(screen.getByLabelText(/Command/)).toBeTruthy()
    await user.click(screen.getByRole('switch', { name: /Interactive/i }))
    expect(onChange).toHaveBeenCalled()
    const lastPayload = JSON.parse(onChange.mock.calls.at(-1)![0] as string)
    expect(lastPayload.interactive).toBe(true)

    await user.click(screen.getByRole('radio', { name: 'JSON' }))
    expect(screen.getByLabelText('Configuration (JSON)')).toBeTruthy()
  })

  it('falls back to JSON editor when no schema properties exist', () => {
    render(
      <SchemaConfigEditor
        value="{}"
        onChange={vi.fn()}
        textareaId="fallback-config"
        jsonLabel="Advanced configuration"
      />,
    )
    expect(screen.getByLabelText('Advanced configuration')).toBeTruthy()
  })
})
