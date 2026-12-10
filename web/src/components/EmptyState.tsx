import type { ReactNode } from 'react'

export interface EmptyStateProps {
  icon?: ReactNode
  title: string
  description: string
  action?: ReactNode
  className?: string
}

export function EmptyState({
  icon,
  title,
  description,
  action,
  className = '',
}: EmptyStateProps) {
  return (
    <div className={['g-empty', className].filter(Boolean).join(' ')}>
      {icon && (
        <div className="g-empty-icon" aria-hidden="true">
          {icon}
        </div>
      )}
      <h3 className="g-empty-title">{title}</h3>
      <p className="g-empty-desc">{description}</p>
      {action && <div>{action}</div>}
    </div>
  )
}
