import { describe, expect, it } from 'vitest'
import { moveTarget, removeTarget } from './target-editor'
import type { Target } from './api'

const targets: Target[] = [{ engine: 'codex', model: 'fast' }, { engine: 'agy', model: 'flash', account_id: 'acct-a' }, { engine: 'claude_code', model: 'sonnet' }]

describe('ordered target editor', () => {
  it('moves a target while preserving the remaining order', () => {
    expect(moveTarget(targets, 1, -1).map(target => target.model)).toEqual(['flash', 'fast', 'sonnet'])
  })

  it('leaves the array unchanged when moving past either edge', () => {
    expect(moveTarget(targets, 0, -1)).toBe(targets)
    expect(moveTarget(targets, 2, 1)).toBe(targets)
  })

  it('removes only the selected target', () => {
    expect(removeTarget(targets, 1)).toEqual([targets[0], targets[2]])
    expect(targets).toHaveLength(3)
  })
})
