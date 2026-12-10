import type { HTMLAttributes, ReactNode } from 'react'

export type BadgeVariant = 'neutral' | 'accent' | 'success' | 'warn' | 'danger' | 'info'
export type BadgeSize = 'sm' | 'md'

export interface BadgeProps extends HTMLAttributes<HTMLSpanElement> {
  variant?: BadgeVariant
  size?: BadgeSize
  icon?: ReactNode
}

export function Badge({
  variant = 'neutral',
  size = 'sm',
  icon,
  children,
  className = '',
  ...rest
}: BadgeProps) {
  const classes = ['g-badge', `g-badge-${variant}`, `g-badge-${size}`, className]
    .filter(Boolean)
    .join(' ')

  return (
    <span className={classes} {...rest}>
      {icon}
      {children}
    </span>
  )
}
