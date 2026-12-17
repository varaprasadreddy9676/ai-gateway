export type Account = { id: string; name: string; engine: string; auth_method: string; health: string; health_detail?: string | null; enabled: boolean; max_concurrency: number; group_name?: string | null; cooldown_until?: string | null; login_expires_at?: string | null; config: Record<string, unknown> }
export type Application = {
  id: string
  name: string
  group_name?: string | null
  disabled: boolean
  allow_workspaces?: boolean
  allow_workspace_writes?: boolean
  max_inflight?: number
  priority?: number
  budget_usd?: number
  budget_alert_pct?: number
  budget_basis?: 'reported_only' | 'include_estimated' | string
  task_retention_hours?: number | null
  request_retention_hours?: number | null
  file_retention_hours?: number | null
  workspace_access_mode?: 'none' | 'acl_read' | 'acl_write' | string
  workspace_runner_uid?: number
  workspace_runner_gid?: number
  webhook_url?: string | null
  webhook_secret_set?: boolean
}
export type WorkspaceAccessOp = {
  id: string
  actor: string
  mode: string
  runner_uid: number
  runner_gid: number
  root_path: string
  rel_path: string
  resolved_path: string
  recursive: boolean
  dirs_updated: number
  files_updated: number
  status: string
  error?: string
  created_at: string
}
export type WorkspaceAccessInfo = {
  application_id: string
  mode: string
  runner_uid: number
  runner_gid: number
  roots: { read_root: string; write_root: string }
  last_operation?: WorkspaceAccessOp | null
}
export type Target = { engine: string; model: string; account_id?: string; effort?: string; speed?: 'standard'|'fast'; allow_custom_model?: boolean }
export type AgentPolicy = { sandbox?: string; allowed_tools?: string[] }
export type EngineCapabilities = {
  structuredOutput: boolean
  tools: boolean
  vision: boolean
  sessions: boolean
  interactiveInput: boolean
  workspaceWrite: boolean
  reasoningEffort: boolean
  maxContextTokens?: number
  maxOutputTokens?: number
  speed?: boolean
}
export type ModelOption = { model: string; label: string; description: string; efforts: string[]; default_effort: string; speeds: {id:string;name:string;description:string}[]; capabilities?: EngineCapabilities; accounts: {account_id:string;account:string}[] }
export type AccountModels = { models: {model:string;label:string;description:string;efforts:string[];default_effort:string;speeds:{id:string;name:string;description:string}[];visible:boolean;context_window?:number|null;max_output?:number|null;tools?:boolean|null;vision?:boolean|null;structured_output?:boolean|null;capabilities?:EngineCapabilities}[]; last_refreshed_at?: string|null; last_error?: string }
export type Profile = { id: string; name: string; kind: string; capability?: string | null; required_capabilities?: string[]; defaults: unknown; timeout_s: number; targets: Target[]; policy?: AgentPolicy }
export type UsageGroupRow = {
  key: string
  label: string
  requests: number
  failures: number
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  reasoning_tokens: number
  cost_micros: number | null
  cost_usd: number | null
  duration_ms: number
}
export type Usage = {
  requests: number
  failures: number
  input_tokens: number
  output_tokens: number
  cached_read_tokens?: number
  cached_write_tokens?: number
  cached_input_tokens?: number
  reasoning_tokens?: number
  duration_ms: number
  cost_micros?: number | null
  cost_usd?: number | null
  group_by?: string
  groups?: UsageGroupRow[]
}
export type ModelPrice = {
  id: number
  engine: string
  model: string
  input_micros_per_1m: number
  output_micros_per_1m: number
  cached_input_micros_per_1m: number
  reasoning_micros_per_1m: number
  effective_from: string
  created_at: string
}
export type ProfileUsage = {
  profile: string
  requests: number
  failures: number
  success_rate: number
  avg_duration_ms: number
  p50_duration_ms: number
  p95_duration_ms: number
  input_tokens: number
  output_tokens: number
  cached_read_tokens: number
  cached_write_tokens: number
  cost_usd: number
}
export type ProfileUsageResponse = {
  from: string
  to: string
  profiles: ProfileUsage[]
}
export type RequestRow = {
  id: number
  application_id?: string | null
  profile: string
  kind: string
  engine?: string
  account_id?: string
  model?: string
  task_id?: string
  started_at: string
  duration_ms: number
  status: string
  error?: unknown
  input_tokens?: number
  output_tokens?: number
  cached_read_tokens?: number
  cached_write_tokens?: number
  cached_input_tokens?: number
  reasoning_tokens?: number
  cost_micros?: number | null
  cost_usd?: number | null
  cost_basis?: string
  usage_source?: string
  reported_at?: string | null
}
export type AdminTask = { id: string; application?: string; application_id?: string; profile: string; engine?: string; account?: string; account_id?: string; status: string; attempt?: number; created_at?: string; started_at?: string; finished_at?: string; duration_ms?: number | null; events?: { type?: string; name?: string; timestamp?: string; created_at?: string; detail?: unknown; data?: unknown }[]; result?: unknown; result_summary?: unknown; artifacts?: unknown[]; attempts?: AdminTask[]; request?: any; response?: any; timeline?: any[] }
export type AdminTaskDetails = { task: AdminTask; events: NonNullable<AdminTask['events']>; events_limit?: number; events_offset?: number; result_summary?: unknown; artifacts?: unknown[]; attempts?: AdminTask[] }
export type AdminOverview = { requests?: number | null; failures?: number | null; success_rate?: number | null; active_tasks?: number | null; queued_tasks?: number | null; connected_accounts?: number | null; issues?: { type?: string; severity?: string; message?: string; account_id?: string; account_name?: string; service?: string }[]; from?: string; to?: string }
export type ActivityBucket = { bucket?: string; timestamp?: string; requests?: number | null; failures?: number | null; tokens?: number | null; input_tokens?: number | null; output_tokens?: number | null }
export type TaskResult = { id: string; profile: string; status: string; input?: unknown; result?: unknown; error?: unknown }
export type LoginSession = { id: string; account_id: string; status: string; verification_url?: string | null; user_code?: string | null; output?: string; created_at: string; finished_at?: string | null }
export type AdminSession = {
  id: string
  application_id: string
  application: string
  profile: string
  engine: string
  account_id?: string | null
  account?: string | null
  agent_session_id?: string | null
  workspace?: string
  workspace_writable?: boolean
  workspace_copy?: boolean
  busy_task_id?: string | null
  delete_requested: boolean
  created_at: string
  last_used_at?: string | null
}
export type WorkerRow = {
  worker_id: string
  role: 'all' | 'tasks' | 'maintenance' | string
  version: string
  started_at: string
  last_seen: string
  age_seconds: number
  leader: boolean
  status: 'online' | 'stale' | 'offline' | string
  running_tasks: number
}
export type QueueStats = {
  depth: number
  oldest_seconds: number
}
export type SystemInfo = {
  config?: Record<string, unknown>
  services: { name: string; status: 'up' | 'down' | 'unknown'; version?: string; uptime_s?: number; last_check?: string; detail?: string; managed: boolean; actions: string[] }[]
  engines: { engine: string; installed: boolean; version?: string; auth_methods: string[]; capabilities: string[] }[]
  worker: { online: boolean; last_heartbeat?: string }
  workers?: WorkerRow[]
  queue?: QueueStats
}
export type EngineDescriptor = {
  name: string
  kind: 'agent' | 'model'
  display_name: string
  description: string
  capabilities?: string[]
  capability_matrix?: EngineCapabilities
  config_schema?: Record<string, unknown>
}
export type EnginesResponse = { engines: EngineDescriptor[] }
export type LogEntry = {
  id: number
  at: string
  level: string
  service: string
  message: string
  attrs?: unknown
}
export type LogsResponse = { logs: LogEntry[]; limit: number }
export type ImageGenerationRequest = {
  model: string
  prompt: string
  n?: number
  size?: string
  response_format?: 'url' | 'b64_json'
  quality?: string
}
export type ImageGenerationItem = {
  url?: string
  b64_json?: string
  revised_prompt?: string
}
export type ImageGenerationResponse = {
  created?: number
  data?: ImageGenerationItem[]
}
export type TranscriptionSegment = {
  id?: number
  start?: number
  end?: number
  text?: string
}
export type TranscriptionResponse = {
  text?: string
  language?: string
  duration?: number
  segments?: TranscriptionSegment[]
}
export type WebhookDelivery = {
  id: number
  application_id: string
  event: string
  task_id?: string | null
  payload: unknown
  status: 'pending' | 'delivering' | 'retry' | 'delivered' | 'dead' | string
  attempts: number
  next_attempt_at?: string | null
  last_status_code?: number | null
  last_error: string
  response_snippet?: string
  request_headers?: Record<string, string>
  created_at: string
  delivered_at?: string | null
}
export type WebhookDeliveriesResponse = {
  items: WebhookDelivery[]
  next_cursor: string | null
}
export type WebhookHealth = {
  configured: boolean
  url?: string
  key_id?: string
  prev_key_id?: string
  secret_expires_at?: string | null
  total: number
  delivered: number
  retry: number
  pending: number
  dead: number
  last_success_at?: string | null
  last_failure_at?: string | null
}
export type WebhookRotationResult = {
  key_id: string
  secret: string
  prev_key_id?: string
  overlap_expires_at: string
}
export type AuthConfig = {
  oidc_enabled: boolean
  break_glass_enabled: boolean
}
export type AdminRole = 'viewer' | 'operator' | 'admin' | 'app-owner'
export type AuthMe = {
  subject: string
  email: string
  name: string
  role: AdminRole | string
  app_ids?: string[]
  auth_method: 'oidc' | 'token' | string
  expires_at?: string | null
  csrf_token?: string
}
export type AuditEntry = {
  id: number
  at: string
  actor: string
  auth_method?: string
  request_id: string
  ip: string
  user_agent: string
  action: string
  resource_type: string
  resource_id: string
  app_id: string
  status: 'success' | 'failure' | string
  error_type: string
  summary: string
  before?: unknown
  after?: unknown
}
export type AuditListResponse = {
  items: AuditEntry[]
  next_cursor: string | null
}
export type ObsWindow = '15m' | '1h' | '6h' | '24h' | '7d'
export type ObservabilitySummary = {
  window: ObsWindow
  generated_at: string
  requests: { total: number; errors: number; error_rate: number; p50_ms: number; p95_ms: number }
  tasks: { queued: number; running: number; succeeded: number; failed: number; cancelled: number }
  queue: { oldest_seconds: number; p95_wait_ms: number }
  workers: { online: number; stale: number }
  accounts: { up: number; down: number; cooldown: number }
}
export type ObservabilitySeriesResponse = {
  metric: string
  window: ObsWindow
  step: number
  points: Record<string, unknown>[]
}
export type ObservabilityBreakdownItem = {
  key: string
  label: string
  tasks: number
  failures: number
  p95_ms: number
  input_tokens: number
  output_tokens: number
  cost_usd: number
  inflight: number
}
export type ObservabilityBreakdownResponse = {
  window: ObsWindow
  group_by: 'app' | 'profile' | 'engine' | 'account'
  items: ObservabilityBreakdownItem[]
}
export type ApiErrorBody = { type: string; message: string; request_id: string; details?: unknown }
export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly type = 'request_failed', readonly requestId?: string, readonly details?: unknown) { super(message); this.name = 'ApiError' }
}

export function normalizeError(status: number, statusText: string, body: unknown, requestId?: string): ApiError {
  const envelope = body && typeof body === 'object' && 'error' in body ? (body as { error?: Partial<ApiErrorBody> }).error : undefined
  return new ApiError(envelope?.message || `${status} ${statusText}`, status, envelope?.type || 'request_failed', envelope?.request_id || requestId, envelope?.details)
}

export async function parseProviderError(response: Response): Promise<ApiError> {
  const requestId = response.headers.get('X-Request-ID') || undefined
  const rawText = await response.text().catch(() => '')
  if (!rawText.trim()) {
    return new ApiError(`${response.status} ${response.statusText}`, response.status, 'provider_error', requestId)
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(rawText)
  } catch {
    return new ApiError(rawText.slice(0, 400), response.status, 'provider_error', requestId, { raw: rawText })
  }
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
    const rec = parsed as Record<string, unknown>
    if (rec.error && typeof rec.error === 'object' && !Array.isArray(rec.error)) {
      const inner = rec.error as Record<string, unknown>
      const msg = typeof inner.message === 'string' && inner.message.trim()
        ? inner.message
        : `${response.status} ${response.statusText}`
      const errType =
        (typeof inner.type === 'string' && inner.type) ||
        (typeof inner.code === 'string' && inner.code) ||
        'provider_error'
      const rid = (typeof inner.request_id === 'string' && inner.request_id) || requestId
      const details = inner.details ?? { provider_error: rec }
      return new ApiError(msg, response.status, errType, rid, details)
    }
    const msg =
      (typeof rec.message === 'string' && rec.message) ||
      (typeof rec.detail === 'string' && rec.detail) ||
      (typeof rec.error === 'string' && rec.error) ||
      `${response.status} ${response.statusText}`
    return new ApiError(msg, response.status, 'provider_error', requestId, { provider_error: rec })
  }
  return new ApiError(String(parsed), response.status, 'provider_error', requestId, { provider_error: parsed })
}

let memoryCSRFToken = ''
let globalSessionExpiredHandler: (() => void) | null = null

export function setMemoryCSRFToken(csrf: string): void {
  memoryCSRFToken = csrf || ''
}

export function registerSessionExpiredHandler(fn: (() => void) | null): void {
  globalSessionExpiredHandler = fn
}

export function readCSRFCookie(): string {
  if (typeof document !== 'undefined') {
    for (const part of document.cookie.split(';')) {
      const trimmed = part.trim()
      if (trimmed.startsWith('gw_admin_csrf=')) {
        return decodeURIComponent(trimmed.slice('gw_admin_csrf='.length))
      }
    }
  }
  return memoryCSRFToken
}

export function createApi(token: string, base = '', getCsrf?: () => string, onSessionExpired?: () => void) {
  async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const method = (init.method || 'GET').toUpperCase()
    const csrf = readCSRFCookie() || getCsrf?.() || ''
    const needsCSRF = !token && csrf && method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS'
    let response: Response
    try {
      response = await fetch(`${base}${path}`, {
        credentials: 'include',
        ...init,
        headers: {
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
          ...(needsCSRF ? { 'X-CSRF-Token': csrf } : {}),
          ...(init.body ? { 'Content-Type': 'application/json' } : {}),
          ...init.headers,
        },
      })
    } catch (error) {
      throw new ApiError(error instanceof Error ? error.message : 'Network request failed', 0, 'network_error')
    }
    if (!response.ok) {
      let body: unknown
      try {
        body = await response.json()
      } catch {
        body = undefined
      }
      const err = normalizeError(response.status, response.statusText, body, response.headers.get('X-Request-ID') || undefined)
      if ((err.status === 401 || err.type === 'session_expired') && !path.startsWith('/admin/v1/auth/') && path !== '/admin/v1/me') {
        ;(onSessionExpired ?? globalSessionExpiredHandler)?.()
      }
      throw err
    }
    if (response.status === 204) return undefined as T
    return response.json() as Promise<T>
  }
  const json = (method: string, data?: unknown): RequestInit => ({ method, ...(data === undefined ? {} : { body: JSON.stringify(data) }) })
  const admin = (path: string) => `/admin/v1${path}`
  return {
    request,
    authConfig: (signal?: AbortSignal) => request<AuthConfig>(admin('/auth/config'), { signal }),
    me: (signal?: AbortSignal) => request<AuthMe>(admin('/me'), { signal }),
    loginWithToken: (adminToken: string) => request<AuthMe>(admin('/auth/token'), json('POST', { token: adminToken })),
    logout: () => request<void>(admin('/auth/logout'), json('POST', {})),
    accounts: (signal?: AbortSignal) => request<Account[]>(admin('/accounts'), { signal }),
    createAccount: (data: Partial<Account> & { auth_method: string }) => request<Account>(admin('/accounts'), json('POST', data)),
    updateAccount: (id: string, data: Partial<Account>) => request<Account>(admin(`/accounts/${encodeURIComponent(id)}`), json('PUT', data)),
    deleteAccount: (id: string) => request<void>(admin(`/accounts/${encodeURIComponent(id)}`), json('DELETE')),
    startLogin: (id: string) => request<{ session: LoginSession }>(admin(`/accounts/${encodeURIComponent(id)}/login`), json('POST', {})),
    getLogin: (id: string, signal?: AbortSignal) => request<LoginSession>(admin(`/logins/${encodeURIComponent(id)}`), { signal }),
    loginInput: (id: string, text: string) => request<void>(admin(`/logins/${encodeURIComponent(id)}/input`), json('POST', { text })),
    cancelLogin: (id: string) => request<void>(admin(`/logins/${encodeURIComponent(id)}`), json('DELETE')),
    setCredentials: (id: string, api_key: string) => request<{ status: string }>(admin(`/accounts/${encodeURIComponent(id)}/credentials`), json('POST', { api_key })),
    deleteAccountCredentials: (id: string) => request<void>(admin(`/accounts/${encodeURIComponent(id)}/credentials`), json('DELETE')),
    testAccount: (id: string) => request<{ status: string }>(admin(`/accounts/${encodeURIComponent(id)}/test`), json('POST', {})),
    accountModels: (id: string, signal?: AbortSignal) => request<AccountModels>(admin(`/accounts/${encodeURIComponent(id)}/models`), { signal }),
    refreshAccountModels: (id: string) => request<void>(admin(`/accounts/${encodeURIComponent(id)}/models/refresh`), json('POST', {})),
    models: (engine: string, signal?: AbortSignal) => request<ModelOption[]>(admin(`/models?engine=${encodeURIComponent(engine)}`), { signal }),
    applications: (signal?: AbortSignal) => request<Application[]>(admin('/applications'), { signal }),
    createApplication: (data: { name: string; group_name?: string }) => request<Application>(admin('/applications'), json('POST', data)),
    setApplicationWebhook: (id: string, data: { url: string; secret?: string }) =>
      request<{ url: string; secret_set: boolean }>(
        admin(`/applications/${encodeURIComponent(id)}/webhook`),
        json('PUT', data),
      ),
    deleteApplicationWebhook: (id: string) =>
      request<void>(admin(`/applications/${encodeURIComponent(id)}/webhook`), json('DELETE')),
    webhookHealth: (id: string, signal?: AbortSignal) =>
      request<WebhookHealth>(admin(`/applications/${encodeURIComponent(id)}/webhooks/health`), { signal }),
    webhookDeliveries: (id: string, query = '', signal?: AbortSignal) =>
      request<WebhookDeliveriesResponse>(admin(`/applications/${encodeURIComponent(id)}/webhooks/deliveries${query}`), { signal }),
    webhookDelivery: (id: string, deliveryId: number, signal?: AbortSignal) =>
      request<WebhookDelivery>(admin(`/applications/${encodeURIComponent(id)}/webhooks/deliveries/${deliveryId}`), { signal }),
    retryWebhookDelivery: (id: string, deliveryId: number) =>
      request<WebhookDelivery>(admin(`/applications/${encodeURIComponent(id)}/webhooks/deliveries/${deliveryId}/retry`), json('POST', {})),
    rotateWebhookSecret: (id: string) =>
      request<WebhookRotationResult>(admin(`/applications/${encodeURIComponent(id)}/webhooks/rotate-secret`), json('POST', {})),
    createKey: (id: string, rate_limit_per_minute = 0) =>
      request<{ id: string; key: string; prefix: string; rate_limit_per_minute?: number }>(
        admin(`/applications/${encodeURIComponent(id)}/keys`),
        json('POST', { rate_limit_per_minute }),
      ),
    applicationKeys: (id: string) =>
      request<{ id: string; prefix: string; rate_limit_per_minute?: number }[]>(
        admin(`/applications/${encodeURIComponent(id)}/keys`),
      ),
    updateKey: (id: string, rate_limit_per_minute: number) =>
      request<{ id: string; rate_limit_per_minute: number }>(
        admin(`/keys/${encodeURIComponent(id)}`),
        json('PATCH', { rate_limit_per_minute }),
      ),
    revokeKey: (id: string) => request<void>(admin(`/keys/${encodeURIComponent(id)}`), json('DELETE')),
    applicationAccounts: async (id: string) => (await request<{ account_ids: string[] }>(admin(`/applications/${encodeURIComponent(id)}/accounts`))).account_ids,
    allowAccounts: (id: string, ids: string[]) => request<{ account_ids: string[] }>(admin(`/applications/${encodeURIComponent(id)}/accounts`), json('PUT', ids)),
    workspaceAccess: (id: string, signal?: AbortSignal) =>
      request<WorkspaceAccessInfo>(admin(`/applications/${encodeURIComponent(id)}/workspace-access`), { signal }),
    applyWorkspaceAccess: (id: string, data: { root: string; path?: string; recursive?: boolean }) =>
      request<WorkspaceAccessOp>(admin(`/applications/${encodeURIComponent(id)}/workspace-access/apply`), json('POST', data)),
    profiles: (signal?: AbortSignal) => request<Profile[]>(admin('/profiles'), { signal }),
    createProfile: (data: Omit<Profile, 'id'>) => request<Profile>(admin('/profiles'), json('POST', data)),
    updateProfile: (id: string, data: Omit<Profile, 'id'>) => request<Profile>(admin(`/profiles/${encodeURIComponent(id)}`), json('PUT', data)),
    deleteProfile: (id: string) => request<void>(admin(`/profiles/${encodeURIComponent(id)}`), json('DELETE')),
    usage: (query = '', signal?: AbortSignal) => request<Usage>(admin(`/usage${query}`), { signal }),
    modelPrices: (signal?: AbortSignal) => request<{ items: ModelPrice[] }>(admin('/usage/prices'), { signal }),
    createModelPrice: (data: Omit<ModelPrice, 'id' | 'created_at' | 'effective_from'> & { effective_from?: string }) =>
      request<ModelPrice>(admin('/usage/prices'), json('POST', data)),
    updateModelPrice: (id: number, data: Omit<ModelPrice, 'id' | 'created_at' | 'effective_from'> & { effective_from?: string }) =>
      request<ModelPrice>(admin(`/usage/prices/${id}`), json('PUT', data)),
    deleteModelPrice: (id: number) => request<void>(admin(`/usage/prices/${id}`), json('DELETE')),
    profileUsage: (query = '', signal?: AbortSignal) =>
      request<ProfileUsageResponse>(admin(`/usage/profiles${query}`), { signal }),
    requests: (query = '', signal?: AbortSignal) => request<{ data: RequestRow[]; limit: number; offset: number }>(admin(`/requests${query}`), { signal }),
    system: (signal?: AbortSignal) => request<SystemInfo>(admin('/system'), { signal }),
    engines: (signal?: AbortSignal) => request<EnginesResponse>(admin('/engines'), { signal }),
    logs: (query = '', signal?: AbortSignal) => request<LogsResponse>(admin(`/logs${query}`), { signal }),
    logsStream: (query = '', lastEventId = 0, signal?: AbortSignal) =>
      fetch(`${base}${admin(`/logs/stream${query}`)}`, {
        credentials: 'include',
        headers: {
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
          Accept: 'text/event-stream',
          ...(lastEventId > 0 ? { 'Last-Event-ID': String(lastEventId) } : {}),
        },
        signal,
      }),
    audit: (query = '', signal?: AbortSignal) =>
      request<AuditListResponse>(admin(`/audit${query}`), { signal }),
    auditGet: (id: number, signal?: AbortSignal) =>
      request<AuditEntry>(admin(`/audit/${id}`), { signal }),
    observabilitySummary: (window: ObsWindow = '1h', signal?: AbortSignal) =>
      request<ObservabilitySummary>(admin(`/observability/summary?window=${encodeURIComponent(window)}`), { signal }),
    observabilitySeries: (metric: string, window: ObsWindow = '1h', step = 60, signal?: AbortSignal) =>
      request<ObservabilitySeriesResponse>(
        admin(`/observability/series?metric=${encodeURIComponent(metric)}&window=${encodeURIComponent(window)}&step=${step}`),
        { signal },
      ),
    observabilityBreakdown: (groupBy: 'app' | 'profile' | 'engine' | 'account', window: ObsWindow = '1h', signal?: AbortSignal) =>
      request<ObservabilityBreakdownResponse>(
        admin(`/observability/breakdown?group_by=${encodeURIComponent(groupBy)}&window=${encodeURIComponent(window)}`),
        { signal },
      ),
    adminSessions: (query = '', signal?: AbortSignal) => request<{ data: AdminSession[]; limit: number; offset: number }>(admin(`/sessions${query}`), { signal }),
    deleteAdminSession: (id: string) => request<{ status: string }>(admin(`/sessions/${encodeURIComponent(id)}`), json('DELETE')),
    overview: (query = '', signal?: AbortSignal) => request<AdminOverview>(admin(`/overview${query}`), { signal }),
    activitySeries: (query = '', signal?: AbortSignal) => request<{ data?: ActivityBucket[]; buckets?: ActivityBucket[] } | ActivityBucket[]>(admin(`/activity/series${query}`), { signal }),
    tasks: (query = '', signal?: AbortSignal) => request<{ data?: AdminTask[]; tasks?: AdminTask[]; limit?: number; offset?: number } | AdminTask[]>(admin(`/tasks${query}`), { signal }),
    taskDetails: (id: string, signal?: AbortSignal) => request<AdminTaskDetails | AdminTask>(admin(`/tasks/${encodeURIComponent(id)}`), { signal }),
    requestDetails: (id: number, signal?: AbortSignal) => request<Record<string, any>>(admin(`/requests/${id}`), { signal }),
    cancelAdminTask: (id: string) => request<void>(admin(`/tasks/${encodeURIComponent(id)}/cancel`), json('POST', {})),
    accountDetails: (id: string, signal?: AbortSignal) => request<Record<string, unknown>>(admin(`/accounts/${encodeURIComponent(id)}/details`), { signal }),
    applicationDetails: (id: string, signal?: AbortSignal) => request<Record<string, unknown>>(admin(`/applications/${encodeURIComponent(id)}/details`), { signal }),
    chat: (key: string, data: unknown, signal?: AbortSignal) => fetch(`${base}/v1/chat/completions`, { method: 'POST', headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, body: JSON.stringify(data), signal }),
    generateImage: (key: string, data: ImageGenerationRequest, signal?: AbortSignal) =>
      fetch(`${base}/v1/images/generations`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
        signal,
      }),
    transcribeAudio: (key: string, formData: FormData, signal?: AbortSignal) =>
      fetch(`${base}/v1/audio/transcriptions`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${key}` },
        body: formData,
        signal,
      }),
    task: (key: string, profile: string, instructions: string, signal?: AbortSignal, files: { name: string; text: string }[] = []) => fetch(`${base}/v1/tasks`, { method: 'POST', headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, body: JSON.stringify({ profile, input: { instructions, files } }), signal }),
    taskEvents: (key: string, id: string, signal: AbortSignal) => fetch(`${base}/v1/tasks/${encodeURIComponent(id)}/events`, { headers: { Authorization: `Bearer ${key}`, Accept: 'text/event-stream' }, signal }),
    getTask: (key: string, id: string, signal?: AbortSignal) => fetch(`${base}/v1/tasks/${encodeURIComponent(id)}`, { headers: { Authorization: `Bearer ${key}` }, signal }),
    sendTaskInput: (key: string, id: string, text: string, signal?: AbortSignal) =>
      fetch(`${base}/v1/tasks/${encodeURIComponent(id)}/input`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ text }),
        signal,
      }),
    cancelTask: (key: string, id: string, signal?: AbortSignal) => fetch(`${base}/v1/tasks/${encodeURIComponent(id)}`, { method: 'DELETE', headers: { Authorization: `Bearer ${key}` }, signal }),
  }
}
export type Api = ReturnType<typeof createApi>
