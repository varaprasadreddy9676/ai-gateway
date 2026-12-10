import type { CSSProperties } from 'react'

export interface SkeletonProps {
  width?: string | number
  height?: string | number
  radius?: string | number
  className?: string
}

export function Skeleton({
  width = '100%',
  height = 16,
  radius,
  className = '',
}: SkeletonProps) {
  const style: CSSProperties = {
    width,
    height,
    ...(radius !== undefined ? { borderRadius: radius } : {}),
  }

  return <div className={['g-skeleton', className].filter(Boolean).join(' ')} style={style} aria-hidden="true" />
}

export interface SkeletonListProps {
  rows?: number
  rowHeight?: number
  className?: string
}

export function SkeletonList({ rows = 4, rowHeight = 44, className = '' }: SkeletonListProps) {
  return (
    <div
      className={['g-skeleton-list', className].filter(Boolean).join(' ')}
      aria-busy="true"
      aria-label="Loading content"
    >
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton key={i} height={rowHeight} />
      ))}
    </div>
  )
}
