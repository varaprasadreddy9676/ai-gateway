import type { HTMLAttributes, ReactNode } from 'react'

export type CardVariant = 'plain' | 'interactive' | 'hero-gradient'

export interface CardProps extends Omit<HTMLAttributes<HTMLElement>, 'title'> {
  variant?: CardVariant
  title?: ReactNode
  description?: ReactNode
  action?: ReactNode
  footer?: ReactNode
}

export function Card({
  variant = 'plain',
  title,
  description,
  action,
  footer,
  children,
  className = '',
  ...rest
}: CardProps) {
  const variantClass =
    variant === 'interactive'
      ? 'g-card-interactive'
      : variant === 'hero-gradient'
        ? 'g-card-hero'
        : ''

  const classes = ['g-card', variantClass, className].filter(Boolean).join(' ')
  const hasHead = Boolean(title || description || action)

  return (
    <section className={classes} {...rest}>
      {hasHead && (
        <div className="g-card-head">
          <div>
            {title && <h2 className="g-card-title">{title}</h2>}
            {description && <p className="g-card-desc">{description}</p>}
          </div>
          {action && <div>{action}</div>}
        </div>
      )}
      {children}
      {footer && <div className="g-card-footer">{footer}</div>}
    </section>
  )
}
