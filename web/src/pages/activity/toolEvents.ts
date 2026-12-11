export function summarizeToolCallInput(input: unknown): string {
  if (!input || typeof input !== 'object' || Array.isArray(input)) {
    return typeof input === 'string' ? input : ''
  }
  const rec = input as Record<string, unknown>
  if (typeof rec.command === 'string' && rec.command.trim()) {
    return rec.command.trim()
  }
  if (typeof rec.query === 'string' && rec.query.trim()) {
    return rec.query.trim()
  }
  if (typeof rec.file_path === 'string' && rec.file_path.trim()) {
    return rec.file_path.trim()
  }
  if (typeof rec.server === 'string' && rec.server && typeof rec.tool === 'string' && rec.tool) {
    return `${rec.server}.${rec.tool}`
  }
  if (typeof rec.tool === 'string' && rec.tool.trim()) {
    return rec.tool.trim()
  }
  return ''
}

export function formatToolOutput(output: unknown): string {
  if (output === null || output === undefined) return ''
  if (typeof output === 'string') return output
  try {
    return JSON.stringify(output, null, 2)
  } catch {
    return String(output)
  }
}
