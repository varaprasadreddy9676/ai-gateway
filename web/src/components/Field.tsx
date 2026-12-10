import type { ReactNode } from 'react'

export interface FieldProps {
  label: string
  htmlFor?: string
  hint?: ReactNode
  error?: string
  required?: boolean
  className?: string
  children: ReactNode
}

export function Field({
  label,
  htmlFor,
  hint,
  error,
  required = false,
  className = '',
  children,
}: FieldProps) {
  return (
    <div className={['g-field', className].filter(Boolean).join(' ')}>
      <label className="g-field-label" htmlFor={htmlFor}>
        <span>{label}</span>
        {required && (
          <span className="g-field-req" aria-hidden="true">
            *
          </span>
        )}
      </label>
      {children}
      {error ? (
        <p className="g-field-error" role="alert">
          {error}
        </p>
      ) : hint ? (
        <p className="g-field-hint">{hint}</p>
      ) : null}
    </div>
  )
}
