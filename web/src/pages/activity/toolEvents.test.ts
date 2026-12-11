import { describe, expect, it } from 'vitest'
import { formatToolOutput, summarizeToolCallInput } from './toolEvents'

describe('tool timeline event formatters', () => {
  it('picks command, query, file_path, or tool for tool_call summaries', () => {
    expect(summarizeToolCallInput({ command: 'ls -la' })).toBe('ls -la')
    expect(summarizeToolCallInput({ query: 'ai gateway webhook' })).toBe('ai gateway webhook')
    expect(summarizeToolCallInput({ file_path: 'internal/api/admin.go' })).toBe(
      'internal/api/admin.go',
    )
    expect(summarizeToolCallInput({ server: 'github', tool: 'get_pr' })).toBe('github.get_pr')
    expect(summarizeToolCallInput({ tool: 'Read' })).toBe('Read')
    expect(summarizeToolCallInput({})).toBe('')
  })

  it('formats string, array, and object tool_result output as-is', () => {
    expect(formatToolOutput('line 1\n(truncated)')).toBe('line 1\n(truncated)')
    expect(formatToolOutput({ status: 'ok' })).toBe('{\n  "status": "ok"\n}')
    expect(formatToolOutput(['a', 'b'])).toBe('[\n  "a",\n  "b"\n]')
    expect(formatToolOutput(null)).toBe('')
  })
})
