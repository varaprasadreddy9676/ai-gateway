import type { Target } from './api'

export function moveTarget(targets: Target[], index: number, direction: -1 | 1): Target[] {
  const nextIndex = index + direction
  if (index < 0 || index >= targets.length || nextIndex < 0 || nextIndex >= targets.length) return targets
  const next = [...targets]
  ;[next[index], next[nextIndex]] = [next[nextIndex], next[index]]
  return next
}

export function removeTarget(targets: Target[], index: number): Target[] {
  return targets.filter((_, i) => i !== index)
}
