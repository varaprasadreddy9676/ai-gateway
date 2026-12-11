import { AlertTriangle, RefreshCw } from 'lucide-react'
import { ApiError } from '../api'
import { Button } from './Button'

export interface ErrorCardProps {
  error: unknown
  title?: string
  onRetry?: () => void
  className?: string
}

function describeError(error: unknown): { message: string; requestId?: string } {
  if (error instanceof ApiError) {
    if (error.status === 0) {
      return {
        message: 'Could not reach the gateway. Check that the server is running and try again.',
      }
    }
    if (error.status === 401) {
      return {
        message: 'Your admin token was rejected or expired. Sign in again to continue.',
        requestId: error.requestId,
      }
    }
    if (error.status === 429 || error.type === 'rate_limited') {
      const details =
        error.details && typeof error.details === 'object'
          ? (error.details as Record<string, unknown>)
          : undefined
      const parts: string[] = []
      if (typeof details?.limit === 'number') {
        const win = typeof details.window === 'string' && details.window ? ` / ${details.window}` : ''
        parts.push(`limit ${details.limit.toLocaleString()}${win}`)
      }
      if (typeof details?.retry_after_seconds === 'number') {
        parts.push(`retry in ${details.retry_after_seconds}s`)
      }
      const suffix = parts.length > 0 ? ` (${parts.join(' · ')})` : ''
      return {
        message: `${error.message}${suffix}`,
        requestId: error.requestId,
      }
    }
    return { message: error.message, requestId: error.requestId }
  }
  if (error instanceof Error) {
    return { message: error.message }
  }
  if (typeof error === 'string' && error) {
    return { message: error }
  }
  return { message: 'Something went wrong while loading this data.' }
}

export function ErrorCard({
  error,
  title = 'Could not load this data',
  onRetry,
  className = '',
}: ErrorCardProps) {
  const { message, requestId } = describeError(error)

  return (
    <div
      className={['g-error-card', className].filter(Boolean).join(' ')}
      role="alert"
    >
      <div className="g-error-card-main">
        <AlertTriangle size={18} className="g-error-card-icon" aria-hidden="true" />
        <div>
          <p className="g-error-card-title">{title}</p>
          <p className="g-error-card-msg">
            {message}
            {requestId ? ` · Request ${requestId}` : ''}
          </p>
        </div>
      </div>
      {onRetry && (
        <Button size="sm" variant="secondary" icon={<RefreshCw size={13} />} onClick={onRetry}>
          Retry
        </Button>
      )}
    </div>
  )
}
