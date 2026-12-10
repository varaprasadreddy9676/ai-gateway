export type Account = {
  id: string; name: string; engine: string; auth_method: string; state_volume: string
  health: string; config: Record<string, unknown>; enabled: boolean; max_concurrency: number
  health_detail?: string | null; group_name?: string | null; cooldown_until?: string | null
}
export type Application = { id: string; name: string; group_name?: string | null; disabled: boolean }
export type Target = { engine: string; model: string; account_id?: string }
export type Profile = { id: string; name: string; kind: string; capability?: string | null; defaults: unknown; timeout_s: number; targets: Target[] }
export type Usage = { requests: number; failures: number; input_tokens: number; output_tokens: number; duration_ms: number }
export type RequestRow = {
  id: number; application_id?: string | null; profile: string; kind: string; engine?: string
  account_id?: string; model?: string; task_id?: string; started_at: string; duration_ms: number
  status: string; error?: unknown; input_tokens?: number; output_tokens?: number
}
export type TaskResult = { id: string; profile: string; status: string; input?: unknown; result?: unknown; error?: unknown }

export class ApiError extends Error {
  constructor(message: string, readonly status: number) { super(message) }
}

export function createApi(token: string, base = '') {
  async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const response = await fetch(`${base}${path}`, {
      ...init,
      headers: { Authorization: `Bearer ${token}`, ...(init.body ? { 'Content-Type': 'application/json' } : {}), ...init.headers },
    })
    if (!response.ok) {
      let message = `${response.status} ${response.statusText}`
      try { const body = await response.json(); message = body.error?.message ?? message } catch { /* use status */ }
      throw new ApiError(message, response.status)
    }
    if (response.status === 204) return undefined as T
    return response.json() as Promise<T>
  }
  const json = (method: string, data?: unknown): RequestInit => ({ method, ...(data === undefined ? {} : { body: JSON.stringify(data) }) })
  const admin = (path: string) => `/admin/v1${path}`
  return {
    request,
    accounts: () => request<Account[]>(admin('/accounts')),
    createAccount: (data: Partial<Account>) => request<Account>(admin('/accounts'), json('POST', data)),
    updateAccount: (id: string, data: Partial<Account>) => request<Account>(admin(`/accounts/${encodeURIComponent(id)}`), json('PUT', data)),
    deleteAccount: (id: string) => request<void>(admin(`/accounts/${encodeURIComponent(id)}`), json('DELETE')),
    applications: () => request<Application[]>(admin('/applications')),
    createApplication: (data: { name: string; group_name?: string }) => request<Application>(admin('/applications'), json('POST', data)),
    createKey: (id: string) => request<{ id: string; key: string; prefix: string }>(admin(`/applications/${encodeURIComponent(id)}/keys`), json('POST', {})),
    applicationKeys: (id: string) => request<{ id: string; prefix: string }[]>(admin(`/applications/${encodeURIComponent(id)}/keys`)),
    revokeKey: (id: string) => request<void>(admin(`/keys/${encodeURIComponent(id)}`), json('DELETE')),
    applicationAccounts: async (id: string) => (await request<{ account_ids: string[] }>(admin(`/applications/${encodeURIComponent(id)}/accounts`))).account_ids,
    allowAccounts: (id: string, ids: string[]) => request<{ account_ids: string[] }>(admin(`/applications/${encodeURIComponent(id)}/accounts`), json('PUT', ids)),
    profiles: () => request<Profile[]>(admin('/profiles')),
    createProfile: (data: Omit<Profile, 'id'>) => request<Profile>(admin('/profiles'), json('POST', data)),
    updateProfile: (id: string, data: Omit<Profile, 'id'>) => request<Profile>(admin(`/profiles/${encodeURIComponent(id)}`), json('PUT', data)),
    deleteProfile: (id: string) => request<void>(admin(`/profiles/${encodeURIComponent(id)}`), json('DELETE')),
    usage: (query = '') => request<Usage>(admin(`/usage${query}`)),
    requests: (query = '') => request<{ data: RequestRow[]; limit: number; offset: number }>(admin(`/requests${query}`)),
    testAccountAction: (id: string, action: 'login' | 'test') => request<unknown>(admin(`/accounts/${encodeURIComponent(id)}/${action}`), json('POST', {})),
    chat: (key: string, data: unknown, signal?: AbortSignal) => fetch(`${base}/v1/chat/completions`, { method: 'POST', headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, body: JSON.stringify(data), signal }),
    task: (key: string, profile: string, instructions: string, signal?: AbortSignal) => fetch(`${base}/v1/tasks?wait=60`, { method: 'POST', headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, body: JSON.stringify({ profile, input: { instructions } }), signal }),
    taskEvents: (key: string, id: string, signal: AbortSignal) => fetch(`${base}/v1/tasks/${encodeURIComponent(id)}/events`, { headers: { Authorization: `Bearer ${key}`, Accept: 'text/event-stream' }, signal }),
    getTask: (key: string, id: string, signal?: AbortSignal) => fetch(`${base}/v1/tasks/${encodeURIComponent(id)}`, { headers: { Authorization: `Bearer ${key}` }, signal }),
  }
}
export type Api = ReturnType<typeof createApi>
