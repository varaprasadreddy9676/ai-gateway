import { describe, expect, it } from 'vitest'
import { isStaleBundleError } from './staleBundle'

describe('isStaleBundleError', () => {
  it('recognizes a missing lazy route chunk', () => {
    expect(isStaleBundleError(new Error('Failed to fetch dynamically imported module: /assets/TaskDetailPage-old.js'))).toBe(true)
    expect(isStaleBundleError('ChunkLoadError: Loading chunk 42 failed.')).toBe(true)
    expect(isStaleBundleError('Importing a module script failed.')).toBe(true)
  })

  it('leaves ordinary application errors alone', () => {
    expect(isStaleBundleError(new Error('Task not found'))).toBe(false)
    expect(isStaleBundleError('network request failed')).toBe(false)
  })
})
