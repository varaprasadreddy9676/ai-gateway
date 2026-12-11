import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApi, parseProviderError } from './api'

afterEach(() => vi.restoreAllMocks())

describe('admin API client', () => {
  it('sends admin credentials and JSON payloads', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ id: 'a1' }), { status: 201 }))
    const api = createApi('admin-secret')
    await api.createApplication({ name: 'console' })
    expect(fetchMock).toHaveBeenCalledWith('/admin/v1/applications', expect.objectContaining({
      method: 'POST',
      headers: { Authorization: 'Bearer admin-secret', 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'console' }),
    }))
  })

  it('surfaces structured API errors with their status', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ error: { type: 'unauthorized', message: 'token required', request_id: 'req-7', details: { reason: 'missing' } } }), { status: 401 }))
    await expect(createApi('bad').accounts()).rejects.toMatchObject({ message: 'token required', status: 401, type: 'unauthorized', requestId: 'req-7', details: { reason: 'missing' } })
  })


  it('sends supported inline text files with agent tasks', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ id: 'task-1' }), { status: 202 }))
    await createApi('gwk_test').task('gwk_test', 'agent-profile', 'Review this file', undefined, [{ name: 'notes.md', text: '# Notes' }])
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect(JSON.parse(String(init.body))).toEqual({ profile: 'agent-profile', input: { instructions: 'Review this file', files: [{ name: 'notes.md', text: '# Notes' }] } })
  })

  it('loads persisted account access for an application', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ account_ids: ['acct-1'] }), { status: 200 }))
    await expect(createApi('admin').applicationAccounts('app/1')).resolves.toEqual(['acct-1'])
    expect(globalThis.fetch).toHaveBeenCalledWith('/admin/v1/applications/app%2F1/accounts', expect.anything())
  })

  it('uses the admin activity endpoints with encoded ids and query filters', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(JSON.stringify({ data: [] }), { status: 200 }))
    const api = createApi('admin')
    await api.overview('?from=2026-12-01&to=2026-12-10')
    await api.activitySeries('?bucket=day')
    await api.tasks('?status=running&limit=50')
    await api.taskDetails('task/one')
    await api.cancelAdminTask('task/one')
    await api.accountDetails('account/one')
    await api.applicationDetails('app/one')

    expect(fetchMock.mock.calls.map(([url, init]) => [url, (init as RequestInit).method || 'GET'])).toEqual([
      ['/admin/v1/overview?from=2026-12-01&to=2026-12-10', 'GET'],
      ['/admin/v1/activity/series?bucket=day', 'GET'],
      ['/admin/v1/tasks?status=running&limit=50', 'GET'],
      ['/admin/v1/tasks/task%2Fone', 'GET'],
      ['/admin/v1/tasks/task%2Fone/cancel', 'POST'],
      ['/admin/v1/accounts/account%2Fone/details', 'GET'],
      ['/admin/v1/applications/app%2Fone/details', 'GET'],
    ])
  })

  it('parses raw provider error JSON cleanly in parseProviderError', async () => {
    const openaiErr = await parseProviderError(
      new Response(
        JSON.stringify({
          error: { message: 'Safety system rejection', type: 'invalid_request_error', code: 'content_policy' },
        }),
        { status: 400 },
      ),
    )
    expect(openaiErr.message).toBe('Safety system rejection')
    expect(openaiErr.status).toBe(400)
    expect(openaiErr.type).toBe('invalid_request_error')
    expect(openaiErr.details).toMatchObject({
      provider_error: { error: { code: 'content_policy' } },
    })

    const detailErr = await parseProviderError(
      new Response(JSON.stringify({ detail: 'Unsupported audio codec' }), { status: 415 }),
    )
    expect(detailErr.message).toBe('Unsupported audio codec')
    expect(detailErr.status).toBe(415)
  })
})
