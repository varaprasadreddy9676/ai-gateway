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
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ error: { message: 'token required' } }), { status: 401 }))
    await expect(createApi('bad').accounts()).rejects.toMatchObject({ message: 'token required', status: 401 })
  })

  it('loads persisted account access for an application', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ account_ids: ['acct-1'] }), { status: 200 }))
    await expect(createApi('admin').applicationAccounts('app/1')).resolves.toEqual(['acct-1'])
    expect(globalThis.fetch).toHaveBeenCalledWith('/admin/v1/applications/app%2F1/accounts', expect.anything())
  })
})
