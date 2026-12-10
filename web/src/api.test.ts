import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApi } from './api'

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
})
