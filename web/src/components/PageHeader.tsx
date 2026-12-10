import { Fragment, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ChevronRight } from 'lucide-react'

export interface BreadcrumbItem {
  label: string
  to?: string
}

export interface PageHeaderProps {
  title: string
  description?: string
  breadcrumbs?: BreadcrumbItem[]
  action?: ReactNode
  className?: string
}

export function PageHeader({
  title,
  description,
  breadcrumbs,
  action,
  className = '',
}: PageHeaderProps) {
  return (
    <header className={['g-page-header', className].filter(Boolean).join(' ')}>
      <div className="g-page-header-main">
        {breadcrumbs && breadcrumbs.length > 0 && (
          <nav className="g-breadcrumbs" aria-label="Breadcrumb">
            {breadcrumbs.map((crumb, idx) => (
              <Fragment key={`${crumb.label}-${idx}`}>
                {idx > 0 && <ChevronRight size={12} aria-hidden="true" />}
                {crumb.to ? (
                  <Link to={crumb.to as never}>{crumb.label}</Link>
                ) : (
                  <span>{crumb.label}</span>
                )}
              </Fragment>
            ))}
          </nav>
        )}
        <h1 className="g-page-title">{title}</h1>
        {description && <p className="g-page-desc">{description}</p>}
      </div>
      {action && <div className="g-page-actions">{action}</div>}
    </header>
  )
}
