import { describe, expect, it, vi } from 'vitest'
import { ApiError, createOpenAPIClient, unwrapOpenAPI } from './client'
import { setMemoryCSRFToken } from '../api'

describe('OpenAPI typed client', () => {
  it('calls typed endpoints and parses valid payloads', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ oidc_enabled: true, break_glass_enabled: false }), {
        status: 200,
        headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'req-1' },
      }),
    )

    const client = createOpenAPIClient({ baseUrl: 'http://localhost', fetch: fetchMock as unknown as typeof fetch })
    const res = await client.GET('/admin/v1/auth/config')
    const data = unwrapOpenAPI(res)

    expect(data.oidc_enabled).toBe(true)
    expect(data.break_glass_enabled).toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('injects X-CSRF-Token on state-changing cookie requests', async () => {
    setMemoryCSRFToken('csrf-test-token')
    let capturedCSRF = ''
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const req = input as Request
      capturedCSRF = req.headers.get('X-CSRF-Token') || ''
      return new Response(null, { status: 204 })
    })

    const client = createOpenAPIClient({ baseUrl: 'http://localhost', fetch: fetchMock as unknown as typeof fetch })
    const res = await client.POST('/admin/v1/auth/logout')

    expect(res.response.status).toBe(204)
    expect(capturedCSRF).toBe('csrf-test-token')
    setMemoryCSRFToken('')
  })

  it('normalizes API error envelopes and triggers onSessionExpired on 401', async () => {
    const onExpired = vi.fn()
    const fetchMock = vi.fn(async () =>
      new Response(
        JSON.stringify({
          error: {
            type: 'session_expired',
            message: 'admin session expired',
            request_id: 'req-401',
            details: null,
          },
        }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    )

    const client = createOpenAPIClient({
      baseUrl: 'http://localhost',
      fetch: fetchMock as unknown as typeof fetch,
      onSessionExpired: onExpired,
    })
    const res = await client.GET('/admin/v1/applications')

    expect(onExpired).toHaveBeenCalledTimes(1)
    expect(() => unwrapOpenAPI(res)).toThrowError(ApiError)
  })
})
