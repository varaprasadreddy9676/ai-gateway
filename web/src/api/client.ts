import createClient from 'openapi-fetch'
import type { paths, components } from './generated/schema'
import { ApiError, normalizeError, readCSRFCookie } from '../api'

export type { paths, components }

export interface TypedClientOptions {
  baseUrl?: string
  token?: string
  getCsrf?: () => string
  onSessionExpired?: () => void
  fetch?: typeof globalThis.fetch
}

/**
 * Create a typed OpenAPI fetch client backed by `openapi-fetch` and the generated `paths` schema.
 * Injects cookie credentials, CSRF tokens on state-changing requests, optional bearer tokens,
 * and normalizes gateway error envelopes into `ApiError`.
 */
export function createOpenAPIClient(options: TypedClientOptions = {}) {
  const defaultBase =
    typeof window !== 'undefined' && window.location?.origin?.startsWith('http') ? window.location.origin : ''
  const { baseUrl = defaultBase, token = '', getCsrf, onSessionExpired, fetch: customFetch } = options
  const client = createClient<paths>({
    baseUrl,
    fetch: customFetch,
    credentials: 'include',
  })

  client.use({
    async onRequest({ request }) {
      const headers = new Headers(request.headers)
      if (token) {
        headers.set('Authorization', `Bearer ${token}`)
      }
      const method = request.method.toUpperCase()
      const csrf = readCSRFCookie() || getCsrf?.() || ''
      if (!token && csrf && method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS') {
        headers.set('X-CSRF-Token', csrf)
      }
      return new Request(request, { headers, credentials: 'include' })
    },
    async onResponse({ request, response }) {
      if (response.status === 401) {
        const pathname = new URL(request.url, 'http://localhost').pathname
        if (!pathname.startsWith('/admin/v1/auth/') && pathname !== '/admin/v1/me') {
          onSessionExpired?.()
        }
      }
      return response
    },
  })

  return client
}

/**
 * Unwrap an `openapi-fetch` result object into data or throw a structured `ApiError`.
 */
export function unwrapOpenAPI<T>(result: { data?: T; error?: unknown; response: Response }): T {
  if (result.error !== undefined || !result.response.ok) {
    throw normalizeError(
      result.response.status,
      result.response.statusText,
      result.error,
      result.response.headers.get('X-Request-ID') || undefined,
    )
  }
  return result.data as T
}

export { ApiError }
