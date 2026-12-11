import { expect, test, type Page } from '@playwright/test'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'

const screenshotsDir = path.resolve('screenshots')

interface MockOptions {
  empty?: boolean
  autoSucceedLogin?: boolean
  unauthenticated?: boolean
  role?: 'admin' | 'operator' | 'viewer' | 'app-owner'
  appIds?: string[]
}

interface MockState {
  accounts: {
    id: string
    name: string
    engine: string
    auth_method: string
    health: string
    health_detail?: string | null
    enabled: boolean
    max_concurrency: number
    group_name?: string | null
    config: Record<string, unknown>
  }[]
  applications: {
    id: string
    name: string
    group_name?: string | null
    disabled: boolean
    webhook_url?: string | null
    webhook_secret_set?: boolean
  }[]
  profiles: {
    id: string
    name: string
    kind: string
    capability?: string | null
    defaults: Record<string, unknown>
    timeout_s: number
    policy?: { sandbox?: string; allowed_tools?: string[] }
    targets: {
      engine: string
      model: string
      account_id?: string
      effort?: string
      speed?: 'standard' | 'fast'
      allow_custom_model?: boolean
    }[]
  }[]
  keysByApp: Map<
    string,
    {
      id: string
      prefix: string
      rate_limit_per_minute?: number
      created_at: string
      last_used_at?: string | null
      revoked_at?: string | null
    }[]
  >
  allowedByApp: Map<string, string[]>
  cancelledLogins: string[]
  deletedAccounts: string[]
  refreshedAccountModels: string[]
  revokedKeys: string[]
  savedAccountLists: { appId: string; accountIds: string[] }[]
  savedProfiles: unknown[]
  requestQueries: URLSearchParams[]
  taskQueries: URLSearchParams[]
  taskInputs: { id: string; text: string; auth: string }[]
}

const DEFAULT_ENGINES = [
  {
    name: 'codex',
    kind: 'agent',
    display_name: 'Codex',
    description: 'OpenAI Codex CLI',
    capabilities: ['tasks', 'sessions', 'subscription', 'api_key'],
  },
  {
    name: 'claude_code',
    kind: 'agent',
    display_name: 'Claude Code',
    description: 'Anthropic Claude Code CLI',
    capabilities: ['tasks', 'sessions', 'subscription', 'api_key'],
  },
  {
    name: 'agy',
    kind: 'agent',
    display_name: 'Antigravity',
    description: 'Google Antigravity CLI',
    capabilities: ['tasks', 'sessions', 'subscription'],
  },
  {
    name: 'custom',
    kind: 'agent',
    display_name: 'Custom CLI',
    description: 'Operator-supplied CLI agent',
    capabilities: ['tasks', 'sessions', 'resume', 'subscription', 'api_key'],
    config_schema: {
      type: 'object',
      required: ['command'],
      properties: {
        command: { type: 'array', items: { type: 'string' } },
        input: { type: 'string', enum: ['stdin', 'arg'], default: 'stdin' },
        output: { type: 'string', enum: ['text', 'json', 'jsonl'], default: 'text' },
        interactive: { type: 'boolean', default: false },
        login_command: { type: 'array', items: { type: 'string' } },
        health_command: { type: 'array', items: { type: 'string' } },
        version_command: { type: 'array', items: { type: 'string' } },
        version_regex: { type: 'string' },
      },
    },
  },
  {
    name: 'openai',
    kind: 'model',
    display_name: 'OpenAI',
    description: 'OpenAI models through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
  {
    name: 'anthropic',
    kind: 'model',
    display_name: 'Anthropic',
    description: 'Anthropic models through Bifrost',
    capabilities: ['chat'],
  },
  {
    name: 'gemini',
    kind: 'model',
    display_name: 'Google Gemini',
    description: 'Gemini models through Bifrost',
    capabilities: ['chat'],
  },
  {
    name: 'ollama',
    kind: 'model',
    display_name: 'Ollama',
    description: 'Local Ollama endpoint through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
  {
    name: 'openai_compatible',
    kind: 'model',
    display_name: 'OpenAI-compatible',
    description: 'Any OpenAI-compatible endpoint through Bifrost',
    capabilities: ['chat', 'embeddings'],
  },
]

const DEFAULT_LOGS = [
  {
    id: 101,
    at: '2026-12-10T09:15:01Z',
    service: 'gateway',
    level: 'info',
    message: 'gateway listening on :8080',
    attrs: { addr: ':8080' },
  },
  {
    id: 102,
    at: '2026-12-10T09:15:02Z',
    service: 'worker',
    level: 'warn',
    message: 'rate limit backoff scheduled',
    attrs: { account_id: 'acct-codex', retry_in_s: 15 },
  },
]

const DEFAULT_ACCOUNT = {
  id: 'acct-codex',
  name: 'Personal Codex',
  engine: 'codex',
  auth_method: 'subscription',
  health: 'up',
  health_detail: 'Authenticated',
  enabled: true,
  max_concurrency: 2,
  group_name: 'personal',
  config: {},
}

const DEFAULT_APP = {
  id: 'app-demo',
  name: 'Console demo',
  group_name: 'production',
  disabled: false,
}

const DEFAULT_PROFILE = {
  id: 'prof-chat',
  name: 'chat-fast',
  kind: 'model',
  capability: 'chat',
  defaults: { temperature: 0.2 },
  timeout_s: 90,
  targets: [
    { engine: 'codex', model: 'gpt-5-codex' },
    { engine: 'claude_code', model: 'sonnet' },
  ],
}

const DEFAULT_USAGE = {
  requests: 12,
  failures: 1,
  input_tokens: 340,
  output_tokens: 912,
  duration_ms: 23000,
}

const TINY_PNG_B64 =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='

const DEFAULT_REQUESTS = [
  {
    id: 12,
    application_id: 'app-demo',
    profile: 'chat-fast',
    kind: 'chat',
    engine: 'codex',
    account_id: 'acct-codex',
    model: 'gpt-5-codex',
    started_at: '2026-12-10T09:15:00Z',
    duration_ms: 830,
    status: 'succeeded',
    input_tokens: 22,
    output_tokens: 41,
  },
  {
    id: 13,
    application_id: 'app-demo',
    profile: 'media-studio',
    kind: 'image',
    engine: 'openai',
    account_id: 'acct-codex',
    model: 'gpt-image-1',
    started_at: '2026-12-10T09:16:00Z',
    duration_ms: 1420,
    status: 'succeeded',
  },
  {
    id: 14,
    application_id: 'app-demo',
    profile: 'whisper-studio',
    kind: 'audio',
    engine: 'openai',
    account_id: 'acct-codex',
    model: 'whisper-1',
    started_at: '2026-12-10T09:17:00Z',
    duration_ms: 910,
    status: 'succeeded',
  },
]

const DEFAULT_TASK = {
  id: 'task-admin-1',
  application: 'Console demo',
  application_id: 'app-demo',
  profile: 'chat-fast',
  engine: 'codex',
  // Intentionally pass raw account ID here to verify UI resolves the human-readable name.
  account: 'acct-codex',
  status: 'succeeded',
  attempt: 1,
  created_at: '2026-12-10T09:00:00Z',
  started_at: '2026-12-10T09:00:01Z',
  duration_ms: 4000,
  result_summary: {
    input_tokens: 4,
    output_tokens: 61,
  },
}

const DEFAULT_TASK_DETAILS = {
  task: DEFAULT_TASK,
  request: {
    application: { id: 'app-demo', name: 'Console demo' },
    profile: 'chat-fast',
    instructions: 'Explain this request',
    inline_files: [],
    uploaded_files: [],
    output_schema: null,
    submitted_at: '2026-12-10T09:00:00Z',
  },
  timeline: [
    {
      id: 1,
      type: 'attempt_started',
      attempt: 1,
      timestamp: '2026-12-10T09:00:01Z',
      offset_ms: 1000,
      data: {
        engine: 'codex',
        model: 'gpt-6.2-sol',
        account_id: 'acct-codex',
        account_name: 'Personal Codex',
        effort: 'high',
        speed: 'fast',
      },
    },
    {
      id: 2,
      type: 'reasoning',
      attempt: 1,
      timestamp: '2026-12-10T09:00:02Z',
      offset_ms: 2000,
      data: { text: 'Inspecting working tree before summarizing' },
    },
    {
      id: 3,
      type: 'tool_call',
      attempt: 1,
      timestamp: '2026-12-10T09:00:02.500Z',
      offset_ms: 2500,
      data: { id: 'call_1', name: 'Bash', input: { command: 'ls -la' } },
    },
    {
      id: 4,
      type: 'tool_result',
      attempt: 1,
      timestamp: '2026-12-10T09:00:03Z',
      offset_ms: 3000,
      data: { id: 'call_1', name: 'Bash', output: 'README.md\n(truncated)', exit_code: 0, is_error: false },
    },
    {
      id: 5,
      type: 'result',
      attempt: 1,
      timestamp: '2026-12-10T09:00:04Z',
      offset_ms: 4000,
      data: { text: 'The final answer is **42**.' },
    },
  ],
  response: {
    text: 'The final answer is **42**.',
    structured: null,
    usage: { input_tokens: 4, output_tokens: 61 },
    error: null,
    artifacts: [],
  },
  events: [],
  result_summary: { input_tokens: 4, output_tokens: 61 },
  artifacts: [],
  attempts: [
    {
      attempt: 1,
      status: 'succeeded',
      engine: 'codex',
      model: 'gpt-6.2-sol',
      account_id: 'acct-codex',
      account: 'Personal Codex',
      started_at: '2026-12-10T09:00:01Z',
      ended_at: '2026-12-10T09:00:04Z',
      duration_ms: 3000,
    },
  ],
}

const INTERACTIVE_TASK = {
  id: 'task-ask-1',
  application: 'Console demo',
  application_id: 'app-demo',
  profile: 'custom-agent',
  engine: 'custom',
  account: 'My Local CLI',
  status: 'running',
  attempt: 1,
  created_at: '2026-12-10T09:14:00Z',
  started_at: '2026-12-10T09:14:01Z',
  duration_ms: null,
}

const INTERACTIVE_TASK_DETAILS = {
  task: INTERACTIVE_TASK,
  request: {
    application: { id: 'app-demo', name: 'Console demo' },
    profile: 'custom-agent',
    instructions: 'Deploy latest migration interactively',
    inline_files: [],
    uploaded_files: [],
    output_schema: null,
    submitted_at: '2026-12-10T09:14:00Z',
  },
  timeline: [
    {
      id: 1,
      type: 'attempt_started',
      attempt: 1,
      timestamp: '2026-12-10T09:14:01Z',
      offset_ms: 1000,
      data: {
        engine: 'custom',
        model: 'my-agent-v1',
        account_id: 'acct-custom',
        account_name: 'My Local CLI',
      },
    },
    {
      id: 2,
      type: 'question',
      attempt: 1,
      timestamp: '2026-12-10T09:14:03Z',
      offset_ms: 3000,
      data: { text: 'Approve running migration?' },
    },
  ],
  response: null,
  events: [],
  artifacts: [],
  attempts: [
    {
      attempt: 1,
      status: 'running',
      engine: 'custom',
      model: 'my-agent-v1',
      account_id: 'acct-custom',
      account: 'My Local CLI',
      started_at: '2026-12-10T09:14:01Z',
    },
  ],
}

test.beforeEach(async ({ page }) => {
  page.on('dialog', (dialog) => {
    void dialog.dismiss()
    throw new Error(`Unexpected native dialog: ${dialog.type()}`)
  })
})

async function mockApi(page: Page, options: MockOptions = {}): Promise<MockState> {
  const empty = Boolean(options.empty)
  const autoSucceedLogin = options.autoSucceedLogin ?? true

  const state: MockState = {
    accounts: empty ? [] : [{ ...DEFAULT_ACCOUNT }],
    applications: empty ? [] : [{ ...DEFAULT_APP }],
    profiles: empty ? [] : [{ ...DEFAULT_PROFILE }],
    keysByApp: new Map(),
    allowedByApp: new Map(empty ? [] : [['app-demo', ['acct-codex']]]),
    cancelledLogins: [],
    deletedAccounts: [],
    refreshedAccountModels: [],
    revokedKeys: [],
    savedAccountLists: [],
    savedProfiles: [],
    requestQueries: [],
    taskQueries: [],
    taskInputs: [],
  }

  let accountModels = [
    {
      model: 'gpt-5-codex',
      label: 'GPT-5 Codex',
      description: 'Flagship coding model',
      efforts: ['low', 'medium', 'high'],
      default_effort: 'medium',
      speeds: [{ id: 'fast', name: 'Fast', description: '2x speed' }],
      visible: true,
    },
  ]

  let loginCounter = 0
  let accountCounter = 0
  let appCounter = 0
  let keyCounter = 0
  let profileCounter = 0
  const loginPollCounts = new Map<string, number>()

  let signedIn = !options.unauthenticated
  const role = options.role ?? 'admin'
  const appIds = options.appIds ?? []
  const currentIdentity = () => ({
    subject: 'e2e-operator',
    email: 'operator@example.test',
    name: 'E2E Operator',
    role,
    app_ids: appIds,
    auth_method: 'token',
    csrf_token: 'e2e-csrf-token',
    expires_at: '2026-12-12T09:15:00Z',
  })

  await page.route('**/admin/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const pathname = url.pathname
    const method = req.method()

    if (pathname === '/admin/v1/auth/config') {
      await route.fulfill({
        json: { oidc_enabled: true, break_glass_enabled: true },
      })
      return
    }

    if (pathname === '/admin/v1/auth/token' && method === 'POST') {
      const body = (req.postDataJSON() ?? {}) as { token?: string }
      if (!body.token || body.token === 'wrong') {
        await route.fulfill({
          status: 401,
          json: { error: { type: 'unauthorized', message: 'invalid admin token', request_id: 'e2e-auth-401', details: null } },
        })
        return
      }
      signedIn = true
      await route.fulfill({ json: currentIdentity() })
      return
    }

    if (pathname === '/admin/v1/auth/logout' && method === 'POST') {
      signedIn = false
      await route.fulfill({ status: 204, body: '' })
      return
    }

    if (pathname === '/admin/v1/me') {
      if (!signedIn) {
        await route.fulfill({
          status: 401,
          json: { error: { type: 'unauthorized', message: 'admin authentication required', request_id: 'e2e-me-401', details: null } },
        })
        return
      }
      await route.fulfill({ json: currentIdentity() })
      return
    }

    if (pathname === '/admin/v1/observability/summary') {
      await route.fulfill({
        json: {
          window: url.searchParams.get('window') || '1h',
          generated_at: '2026-12-10T09:15:00Z',
          requests: { total: 42, errors: 1, error_rate: 0.0238, p50_ms: 180, p95_ms: 920 },
          tasks: { queued: 2, running: 1, succeeded: 38, failed: 1, cancelled: 0 },
          queue: { oldest_seconds: 12, p95_wait_ms: 340 },
          workers: { online: 2, stale: 0 },
          accounts: { up: 1, down: 0, cooldown: 0 },
        },
      })
      return
    }

    if (pathname === '/admin/v1/observability/series') {
      await route.fulfill({
        json: {
          metric: url.searchParams.get('metric') || 'tasks',
          window: url.searchParams.get('window') || '1h',
          step: 60,
          points: [
            { at: '2026-12-10T09:00:00Z', succeeded: 18, failed: 0, cancelled: 0, queued: 1, requests: 20, errors: 0, p50_ms: 160, p95_ms: 700, cost_usd: 0.42 },
            { at: '2026-12-10T09:10:00Z', succeeded: 20, failed: 1, cancelled: 0, queued: 2, requests: 22, errors: 1, p50_ms: 190, p95_ms: 920, cost_usd: 0.51 },
          ],
        },
      })
      return
    }

    if (pathname === '/admin/v1/observability/breakdown') {
      await route.fulfill({
        json: {
          window: url.searchParams.get('window') || '1h',
          group_by: url.searchParams.get('group_by') || 'app',
          items: [
            {
              key: 'app-demo',
              label: 'Console demo',
              tasks: 42,
              failures: 1,
              p95_ms: 920,
              input_tokens: 12000,
              output_tokens: 4500,
              cost_usd: 0.93,
              inflight: 1,
            },
          ],
        },
      })
      return
    }

    if (pathname === '/admin/v1/audit') {
      const items = [
        {
          id: 501,
          at: '2026-12-10T09:14:00Z',
          actor: 'operator@example.test',
          auth_method: 'token',
          request_id: 'req-audit-501',
          ip: '127.0.0.1',
          user_agent: 'Playwright',
          action: 'application.create',
          resource_type: 'application',
          resource_id: 'app-demo',
          app_id: 'app-demo',
          status: 'success',
          error_type: '',
          summary: 'Created application Console demo',
          before: null,
          after: { name: 'Console demo', disabled: false },
        },
      ]
      const actFilter = url.searchParams.get('action') || ''
      await route.fulfill({
        json: {
          items: actFilter ? items.filter((it) => it.action.includes(actFilter)) : items,
          next_cursor: null,
        },
      })
      return
    }

    if (pathname.startsWith('/admin/v1/audit/')) {
      await route.fulfill({
        json: {
          id: 501,
          at: '2026-12-10T09:14:00Z',
          actor: 'operator@example.test',
          auth_method: 'token',
          request_id: 'req-audit-501',
          ip: '127.0.0.1',
          user_agent: 'Playwright',
          action: 'application.create',
          resource_type: 'application',
          resource_id: 'app-demo',
          app_id: 'app-demo',
          status: 'success',
          error_type: '',
          summary: 'Created application Console demo',
          before: null,
          after: { name: 'Console demo', disabled: false },
        },
      })
      return
    }

    if (pathname === '/admin/v1/usage/prices') {
      if (method === 'POST') {
        const body = req.postDataJSON() as Record<string, unknown>
        await route.fulfill({
          status: 201,
          json: {
            id: 99,
            engine: String(body.engine ?? 'openai'),
            model: String(body.model ?? 'gpt-4o-mini'),
            input_micros_per_1m: Number(body.input_micros_per_1m ?? 150000),
            output_micros_per_1m: Number(body.output_micros_per_1m ?? 600000),
            cached_input_micros_per_1m: Number(body.cached_input_micros_per_1m ?? 0),
            reasoning_micros_per_1m: Number(body.reasoning_micros_per_1m ?? 0),
            effective_from: '2026-12-10T00:00:00Z',
            created_at: '2026-12-10T00:00:00Z',
          },
        })
        return
      }
      await route.fulfill({
        json: {
          items: [
            {
              id: 1,
              engine: 'openai',
              model: 'gpt-4o-mini',
              input_micros_per_1m: 150000,
              output_micros_per_1m: 600000,
              cached_input_micros_per_1m: 75000,
              reasoning_micros_per_1m: 0,
              effective_from: '2026-12-01T00:00:00Z',
              created_at: '2026-12-01T00:00:00Z',
            },
          ],
        },
      })
      return
    }

    if (pathname === '/admin/v1/system') {
      await route.fulfill({
        json: {
          services: [
            {
              name: 'gateway',
              status: 'up',
              version: '0.4.2',
              uptime_s: 86400,
              last_check: '2026-12-10T09:15:00Z',
              managed: true,
              actions: [],
            },
            {
              name: 'postgres',
              status: 'up',
              version: '16.4',
              uptime_s: 86400,
              last_check: '2026-12-10T09:15:00Z',
              managed: false,
              actions: [],
            },
          ],
          engines: [
            {
              engine: 'codex',
              installed: true,
              version: 'WARNING: proc unavailable\ncodex-cli 0.175.0',
              auth_methods: ['subscription'],
              capabilities: ['chat', 'agent'],
            },
            {
              engine: 'claude_code',
              installed: true,
              version: 'claude 2.1.42',
              auth_methods: ['subscription'],
              capabilities: ['chat', 'agent'],
            },
          ],
          worker: { online: true, last_heartbeat: '2026-12-10T09:15:00Z' },
          workers: [
            {
              worker_id: 'worker-alpha',
              role: 'all',
              version: '0.4.2',
              started_at: '2026-12-10T08:00:00Z',
              last_seen: '2026-12-10T09:15:00Z',
              age_seconds: 2,
              leader: true,
              status: 'online',
              running_tasks: 1,
            },
            {
              worker_id: 'worker-beta',
              role: 'tasks',
              version: '0.4.2',
              started_at: '2026-12-10T08:05:00Z',
              last_seen: '2026-12-10T09:14:58Z',
              age_seconds: 4,
              leader: false,
              status: 'online',
              running_tasks: 0,
            },
          ],
          queue: { depth: 2, oldest_seconds: 12 },
          config: {
            log_stream_level: 'info',
            log_retention: '168h',
            cli_dir: '/var/lib/gw/clis',
          },
        },
      })
      return
    }

    if (pathname === '/admin/v1/engines') {
      await route.fulfill({
        json: { engines: DEFAULT_ENGINES },
      })
      return
    }

    if (pathname === '/admin/v1/logs/stream') {
      const after = Number(req.headers()['last-event-id'] || url.searchParams.get('after') || 0)
      const service = url.searchParams.get('service') || ''
      const streamedEntry = {
        id: 103,
        at: '2026-12-10T09:15:03Z',
        service: 'worker',
        level: 'info',
        message: 'streamed worker tick',
        attrs: { streamed: true },
      }
      const includeEvent = after < 103 && (!service || service === 'worker')
      const body =
        ': connected\n\n' +
        (includeEvent ? `id: 103\nevent: log\ndata: ${JSON.stringify(streamedEntry)}\n\n` : '')
      await route.fulfill({
        status: 200,
        contentType: 'text/event-stream',
        body,
      })
      return
    }

    if (pathname === '/admin/v1/logs') {
      const after = Number(url.searchParams.get('after') || 0)
      const service = url.searchParams.get('service') || ''
      const level = url.searchParams.get('level') || ''
      const minRank: Record<string, number> = { debug: 0, info: 1, warn: 2, error: 3 }
      const filtered = DEFAULT_LOGS.filter((entry) => {
        if (after && entry.id <= after) return false
        if (service && entry.service !== service) return false
        if (level && minRank[entry.level] < (minRank[level] ?? 0)) return false
        return true
      })
      await route.fulfill({
        json: { logs: [...filtered].reverse(), limit: Number(url.searchParams.get('limit') || 200) },
      })
      return
    }

    if (pathname === '/admin/v1/accounts') {
      if (method === 'POST') {
        accountCounter += 1
        const body = req.postDataJSON() as Record<string, unknown>
        const item = {
          id: `acct-new-${accountCounter}`,
          name: String(body.name ?? 'New account'),
          engine: String(body.engine ?? 'codex'),
          auth_method: String(body.auth_method ?? 'subscription'),
          health: 'unknown',
          health_detail: null,
          enabled: body.enabled !== false,
          max_concurrency: Number(body.max_concurrency ?? 1),
          group_name: typeof body.group_name === 'string' ? body.group_name : null,
          config: (body.config as Record<string, unknown>) ?? {},
        }
        state.accounts.push(item)
        await route.fulfill({ status: 201, json: item })
        return
      }
      await route.fulfill({ json: state.accounts })
      return
    }

    const accountSubMatch = pathname.match(/^\/admin\/v1\/accounts\/([^/]+)(?:\/(.+))?$/)
    if (accountSubMatch) {
      const accountId = decodeURIComponent(accountSubMatch[1])
      const sub = accountSubMatch[2] ?? ''

      if (!sub && method === 'DELETE') {
        state.deletedAccounts.push(accountId)
        state.accounts = state.accounts.filter((a) => a.id !== accountId)
        await route.fulfill({ status: 204, body: '' })
        return
      }

      if (sub === 'login' && method === 'POST') {
        loginCounter += 1
        const sid = `login-${loginCounter}`
        loginPollCounts.set(sid, 0)
        await route.fulfill({
          status: 202,
          json: {
            session: {
              id: sid,
              account_id: accountId,
              status: 'pending',
              verification_url: 'https://accounts.example.test/device',
              user_code: 'ABCD-EFGH',
              output: 'Waiting for authentication',
              created_at: '2026-12-10T09:00:00Z',
              finished_at: null,
            },
          },
        })
        return
      }

      if (sub === 'test' && method === 'POST') {
        await route.fulfill({ json: { status: 'checked' } })
        return
      }

      if (sub === 'models/refresh' && method === 'POST') {
        state.refreshedAccountModels.push(accountId)
        accountModels = [
          ...accountModels,
          {
            model: 'gpt-6-codex',
            label: 'GPT-6 Codex',
            description: 'Next-gen coding model',
            efforts: ['low', 'medium', 'high'],
            default_effort: 'high',
            speeds: [{ id: 'fast', name: 'Fast', description: '2x speed' }],
            visible: true,
          },
        ]
        await route.fulfill({ status: 202, body: '' })
        return
      }

      if (sub === 'models') {
        await route.fulfill({
          json: {
            models: accountModels,
            last_refreshed_at: '2026-12-10T09:00:00Z',
            last_error: '',
          },
        })
        return
      }

      if (sub === 'webhook') {
        if (method === 'PUT') {
          const body = req.postDataJSON() as { url: string; secret?: string }
          if (app) {
            app.webhook_url = body.url
            app.webhook_secret_set = Boolean(body.secret) || Boolean(app.webhook_secret_set)
          }
          await route.fulfill({ json: { url: body.url, secret_set: true } })
          return
        }
        if (method === 'DELETE') {
          if (app) {
            app.webhook_url = null
            app.webhook_secret_set = false
          }
          await route.fulfill({ status: 204, body: '' })
          return
        }
      }

      if (sub === 'webhooks/health') {
        await route.fulfill({
          json: {
            configured: true,
            url: app?.webhook_url || 'https://hooks.example.test/gw',
            key_id: 'wk-1',
            total: 10,
            delivered: 9,
            retry: 0,
            pending: 0,
            dead: 1,
            last_success_at: '2026-12-10T09:15:00Z',
            last_failure_at: '2026-12-10T09:12:00Z',
          },
        })
        return
      }

      if (sub === 'webhooks/deliveries') {
        await route.fulfill({
          json: {
            items: [
              {
                id: 71,
                application_id: appId,
                event: 'task.completed',
                task_id: 'task-admin-1',
                payload: { status: 'succeeded' },
                status: 'dead',
                attempts: 1,
                last_status_code: 400,
                last_error: 'HTTP 400 Bad Request',
                created_at: '2026-12-10T09:12:00Z',
              },
            ],
            next_cursor: null,
          },
        })
        return
      }

      if (sub === 'webhooks/rotate-secret' && method === 'POST') {
        await route.fulfill({
          json: {
            key_id: 'wk-2',
            secret: 'rotated-webhook-secret-once-revealed',
            prev_key_id: 'wk-1',
            overlap_expires_at: '2026-12-11T09:15:00Z',
          },
        })
        return
      }

      if (sub.endsWith('/retry') && method === 'POST') {
        await route.fulfill({
          status: 202,
          json: {
            id: 71,
            application_id: appId,
            event: 'task.completed',
            task_id: 'task-admin-1',
            payload: { status: 'succeeded' },
            status: 'pending',
            attempts: 1,
            last_error: '',
            created_at: '2026-12-10T09:12:00Z',
          },
        })
        return
      }

      if (sub === 'workspace-access') {
        await route.fulfill({
          json: {
            application_id: appId,
            mode: 'acl_read',
            runner_uid: 65532,
            runner_gid: 65532,
            roots: { read_root: '/srv/workspaces', write_root: '/srv/workspaces-rw' },
            last_operation: null,
          },
        })
        return
      }

      if (sub === 'workspace-access/apply' && method === 'POST') {
        await route.fulfill({
          json: {
            id: 'op-acl-1',
            actor: 'operator@example.test',
            mode: 'acl_read',
            runner_uid: 65532,
            runner_gid: 65532,
            root_path: '/srv/workspaces',
            rel_path: 'repo',
            resolved_path: '/srv/workspaces/repo',
            recursive: true,
            dirs_updated: 3,
            files_updated: 14,
            status: 'succeeded',
            created_at: '2026-12-10T09:15:00Z',
          },
        })
        return
      }

      if (sub === 'details') {
        const account = state.accounts.find((a) => a.id === accountId) ?? DEFAULT_ACCOUNT
        await route.fulfill({
          json: {
            account,
            applications: empty ? [] : [DEFAULT_APP],
            recent_requests: empty ? [] : DEFAULT_REQUESTS,
            active_tasks: [],
            login_expires_at: null,
            last_health_check: '2026-12-10T09:00:00Z',
            engine_version: '0.175.0',
          },
        })
        return
      }
    }

    const loginMatch = pathname.match(/^\/admin\/v1\/logins\/([^/]+)(?:\/(.+))?$/)
    if (loginMatch) {
      const sid = decodeURIComponent(loginMatch[1])
      const sub = loginMatch[2] ?? ''
      if (sub === 'input' && method === 'POST') {
        await route.fulfill({ status: 204, body: '' })
        return
      }
      if (!sub && method === 'DELETE') {
        state.cancelledLogins.push(sid)
        await route.fulfill({ status: 204, body: '' })
        return
      }
      const nextCount = (loginPollCounts.get(sid) ?? 0) + 1
      loginPollCounts.set(sid, nextCount)
      const status = autoSucceedLogin && nextCount >= 2 ? 'succeeded' : 'waiting_for_user'
      await route.fulfill({
        json: {
          id: sid,
          account_id: state.accounts[state.accounts.length - 1]?.id ?? 'acct-new-1',
          status,
          verification_url: 'https://accounts.example.test/device',
          user_code: 'ABCD-EFGH',
          output: 'Waiting for authentication',
          created_at: '2026-12-10T09:00:00Z',
          finished_at: status === 'succeeded' ? '2026-12-10T09:00:03Z' : null,
        },
      })
      return
    }

    if (pathname === '/admin/v1/models') {
      await route.fulfill({
        json: [
          {
            model: 'gpt-6-luna',
            label: 'GPT-6-Luna',
            description: 'Fast coding model',
            efforts: ['low', 'medium', 'high'],
            default_effort: 'medium',
            speeds: [{ id: 'priority', name: 'Fast', description: '2x speed, increased usage' }],
            accounts: [{ account_id: 'acct-codex', account: 'Personal Codex' }],
          },
          {
            model: 'gpt-5-codex',
            label: 'GPT-5 Codex',
            description: 'Balanced coding model',
            efforts: ['low', 'medium', 'high'],
            default_effort: 'medium',
            speeds: [],
            accounts: [{ account_id: 'acct-codex', account: 'Personal Codex' }],
          },
        ],
      })
      return
    }

    if (pathname === '/admin/v1/applications') {
      if (method === 'POST') {
        appCounter += 1
        const body = req.postDataJSON() as { name: string; group_name?: string }
        const created = {
          id: `app-new-${appCounter}`,
          name: body.name,
          group_name: body.group_name ?? null,
          disabled: false,
        }
        state.applications.push(created)
        state.keysByApp.set(created.id, [])
        state.allowedByApp.set(created.id, [])
        await route.fulfill({ status: 201, json: created })
        return
      }
      await route.fulfill({ json: state.applications })
      return
    }

    const appSubMatch = pathname.match(/^\/admin\/v1\/applications\/([^/]+)(?:\/(.+))?$/)
    if (appSubMatch) {
      const appId = decodeURIComponent(appSubMatch[1])
      const sub = appSubMatch[2] ?? ''
      const app = state.applications.find((a) => a.id === appId)

      if (sub === 'keys') {
        const list = state.keysByApp.get(appId) ?? []
        if (method === 'POST') {
          keyCounter += 1
          let body: { rate_limit_per_minute?: number } = {}
          try {
            body = (req.postDataJSON() as { rate_limit_per_minute?: number }) ?? {}
          } catch {
            body = {}
          }
          const rateLimit = Number(body.rate_limit_per_minute ?? 0)
          const key = {
            id: `key-${keyCounter}`,
            prefix: 'gwk_demo',
            rate_limit_per_minute: rateLimit,
            created_at: '2026-12-10T09:00:00Z',
            last_used_at: null,
            revoked_at: null,
          }
          list.push(key)
          state.keysByApp.set(appId, list)
          await route.fulfill({
            status: 201,
            json: {
              id: key.id,
              prefix: key.prefix,
              key: 'gwk_demo_once',
              rate_limit_per_minute: rateLimit,
            },
          })
          return
        }
        await route.fulfill({ json: list })
        return
      }

      if (sub === 'accounts') {
        if (method === 'PUT') {
          const ids = req.postDataJSON() as string[]
          state.savedAccountLists.push({ appId, accountIds: ids })
          state.allowedByApp.set(appId, ids)
          await route.fulfill({ json: { account_ids: ids } })
          return
        }
        await route.fulfill({ json: { account_ids: state.allowedByApp.get(appId) ?? [] } })
        return
      }

      if (sub === 'webhook') {
        if (method === 'PUT') {
          const body = req.postDataJSON() as { url: string; secret?: string }
          if (app) {
            app.webhook_url = body.url
            app.webhook_secret_set = Boolean(body.secret) || Boolean(app.webhook_secret_set)
          }
          await route.fulfill({ json: { url: body.url, secret_set: true } })
          return
        }
        if (method === 'DELETE') {
          if (app) {
            app.webhook_url = null
            app.webhook_secret_set = false
          }
          await route.fulfill({ status: 204, body: '' })
          return
        }
      }

      if (sub === 'webhooks/health') {
        await route.fulfill({
          json: {
            configured: true,
            url: app?.webhook_url || 'https://hooks.example.test/gw',
            key_id: 'wk-1',
            total: 10,
            delivered: 9,
            retry: 0,
            pending: 0,
            dead: 1,
            last_success_at: '2026-12-10T09:15:00Z',
            last_failure_at: '2026-12-10T09:12:00Z',
          },
        })
        return
      }

      if (sub === 'webhooks/deliveries') {
        await route.fulfill({
          json: {
            items: [
              {
                id: 71,
                application_id: appId,
                event: 'task.completed',
                task_id: 'task-admin-1',
                payload: { status: 'succeeded' },
                status: 'dead',
                attempts: 1,
                last_status_code: 400,
                last_error: 'HTTP 400 Bad Request',
                created_at: '2026-12-10T09:12:00Z',
              },
            ],
            next_cursor: null,
          },
        })
        return
      }

      if (sub === 'webhooks/rotate-secret' && method === 'POST') {
        await route.fulfill({
          json: {
            key_id: 'wk-2',
            secret: 'rotated-webhook-secret-once-revealed',
            prev_key_id: 'wk-1',
            overlap_expires_at: '2026-12-11T09:15:00Z',
          },
        })
        return
      }

      if (sub.endsWith('/retry') && method === 'POST') {
        await route.fulfill({
          status: 202,
          json: {
            id: 71,
            application_id: appId,
            event: 'task.completed',
            task_id: 'task-admin-1',
            payload: { status: 'succeeded' },
            status: 'pending',
            attempts: 1,
            last_error: '',
            created_at: '2026-12-10T09:12:00Z',
          },
        })
        return
      }

      if (sub === 'workspace-access') {
        await route.fulfill({
          json: {
            application_id: appId,
            mode: 'acl_read',
            runner_uid: 65532,
            runner_gid: 65532,
            roots: { read_root: '/srv/workspaces', write_root: '/srv/workspaces-rw' },
            last_operation: null,
          },
        })
        return
      }

      if (sub === 'workspace-access/apply' && method === 'POST') {
        await route.fulfill({
          json: {
            id: 'op-acl-1',
            actor: 'operator@example.test',
            mode: 'acl_read',
            runner_uid: 65532,
            runner_gid: 65532,
            root_path: '/srv/workspaces',
            rel_path: 'repo',
            resolved_path: '/srv/workspaces/repo',
            recursive: true,
            dirs_updated: 3,
            files_updated: 14,
            status: 'succeeded',
            created_at: '2026-12-10T09:15:00Z',
          },
        })
        return
      }

      if (sub === 'details') {
        if (!app) {
          await route.fulfill({
            status: 404,
            json: {
              error: { type: 'not_found', message: 'App not found', request_id: 'e2e-404', details: null },
            },
          })
          return
        }
        const allowedIds = state.allowedByApp.get(appId) ?? []
        const allowedAccounts = state.accounts.filter((a) => allowedIds.includes(a.id))
        await route.fulfill({
          json: {
            application: app,
            allowed_accounts: allowedAccounts,
            keys: state.keysByApp.get(appId) ?? [],
            request_volume_7d: empty ? { requests: 0, failures: 0, input_tokens: 0, output_tokens: 0, duration_ms: 0 } : DEFAULT_USAGE,
            last_activity: empty ? null : '2026-12-10T09:15:00Z',
          },
        })
        return
      }
    }

    const keyMatch = pathname.match(/^\/admin\/v1\/keys\/([^/]+)$/)
    if (keyMatch && method === 'PATCH') {
      const keyId = decodeURIComponent(keyMatch[1])
      const body = req.postDataJSON() as { rate_limit_per_minute?: number }
      const rateLimit = Number(body.rate_limit_per_minute ?? 0)
      for (const list of state.keysByApp.values()) {
        const target = list.find((k) => k.id === keyId)
        if (target) target.rate_limit_per_minute = rateLimit
      }
      await route.fulfill({ json: { id: keyId, rate_limit_per_minute: rateLimit } })
      return
    }
    if (keyMatch && method === 'DELETE') {
      const keyId = decodeURIComponent(keyMatch[1])
      state.revokedKeys.push(keyId)
      for (const list of state.keysByApp.values()) {
        const target = list.find((k) => k.id === keyId)
        if (target) target.revoked_at = '2026-12-10T09:30:00Z'
      }
      await route.fulfill({ status: 204, body: '' })
      return
    }

    if (pathname === '/admin/v1/profiles') {
      if (method === 'POST') {
        profileCounter += 1
        const body = req.postDataJSON() as Record<string, unknown>
        state.savedProfiles.push(body)
        const created = {
          id: `prof-new-${profileCounter}`,
          name: String(body.name ?? 'new-profile'),
          kind: String(body.kind ?? 'model'),
          capability: typeof body.capability === 'string' ? body.capability : null,
          defaults: (body.defaults as Record<string, unknown>) ?? {},
          timeout_s: Number(body.timeout_s ?? 600),
          ...(body.policy ? { policy: body.policy as { sandbox?: string; allowed_tools?: string[] } } : {}),
          targets: (body.targets as MockState['profiles'][number]['targets']) ?? [],
        }
        state.profiles.push(created)
        await route.fulfill({ status: 201, json: created })
        return
      }
      await route.fulfill({ json: state.profiles })
      return
    }

    const profileMatch = pathname.match(/^\/admin\/v1\/profiles\/([^/]+)$/)
    if (profileMatch) {
      const profileId = decodeURIComponent(profileMatch[1])
      if (method === 'PUT') {
        const body = req.postDataJSON() as Record<string, unknown>
        state.savedProfiles.push(body)
        const idx = state.profiles.findIndex((p) => p.id === profileId)
        const updated = { ...(state.profiles[idx] ?? DEFAULT_PROFILE), ...body }
        if (idx >= 0) state.profiles[idx] = updated as MockState['profiles'][number]
        await route.fulfill({ json: updated })
        return
      }
      if (method === 'DELETE') {
        state.profiles = state.profiles.filter((p) => p.id !== profileId)
        await route.fulfill({ status: 204, body: '' })
        return
      }
    }

    if (pathname === '/admin/v1/overview') {
      await route.fulfill({
        json: empty
          ? {
              requests: 0,
              failures: 0,
              success_rate: null,
              active_tasks: 0,
              queued_tasks: 0,
              connected_accounts: 0,
              issues: [],
            }
          : {
              requests: 12,
              failures: 1,
              success_rate: 91.7,
              active_tasks: 1,
              queued_tasks: 2,
              connected_accounts: 1,
              issues: [],
            },
      })
      return
    }

    if (pathname === '/admin/v1/activity/series') {
      await route.fulfill({
        json: {
          data: empty
            ? []
            : [
                {
                  bucket: '2026-12-09T00:00:00Z',
                  requests: 4,
                  failures: 0,
                  input_tokens: 100,
                  output_tokens: 200,
                },
                {
                  bucket: '2026-12-10T00:00:00Z',
                  requests: 8,
                  failures: 1,
                  input_tokens: 240,
                  output_tokens: 712,
                },
              ],
        },
      })
      return
    }

    if (pathname === '/admin/v1/usage') {
      await route.fulfill({
        json: empty
          ? { requests: 0, failures: 0, input_tokens: 0, output_tokens: 0, duration_ms: 0 }
          : DEFAULT_USAGE,
      })
      return
    }

    if (pathname === '/admin/v1/usage/profiles') {
      await route.fulfill({
        json: {
          from: '2026-12-04T00:00:00Z',
          to: '2026-12-11T00:00:00Z',
          profiles: empty
            ? []
            : [
                {
                  profile: 'rag-answer',
                  requests: 120,
                  failures: 3,
                  success_rate: 0.975,
                  avg_duration_ms: 1840.5,
                  p50_duration_ms: 1502,
                  p95_duration_ms: 4200,
                  input_tokens: 984000,
                  output_tokens: 61000,
                  cached_read_tokens: 720000,
                  cached_write_tokens: 40000,
                  cost_usd: 12.4,
                },
              ],
        },
      })
      return
    }

    if (pathname === '/admin/v1/requests') {
      state.requestQueries.push(url.searchParams)
      await route.fulfill({
        json: { data: empty ? [] : DEFAULT_REQUESTS, limit: 50, offset: 0 },
      })
      return
    }

    if (pathname.startsWith('/admin/v1/requests/')) {
      const id = Number(pathname.split('/').pop() || '12')
      const base = DEFAULT_REQUESTS.find((r) => r.id === id) ?? DEFAULT_REQUESTS[0]
      await route.fulfill({
        json: {
          ...base,
          application: DEFAULT_APP,
          account: DEFAULT_ACCOUNT,
          request_body:
            base.kind === 'image'
              ? { prompt: 'Lighthouse at dusk' }
              : base.kind === 'audio'
                ? { language: 'en' }
                : { messages: [{ role: 'user', content: 'Hello' }] },
          response_body:
            base.kind === 'image'
              ? { data: [{ b64_json: TINY_PNG_B64, revised_prompt: 'Warm coastal lighthouse' }] }
              : base.kind === 'audio'
                ? { text: 'Archived meeting summary transcript.' }
                : { text: 'Hi there!' },
        },
      })
      return
    }

    if (pathname === '/admin/v1/tasks') {
      state.taskQueries.push(url.searchParams)
      await route.fulfill({
        json: { data: empty ? [] : [DEFAULT_TASK], limit: 50, offset: 0 },
      })
      return
    }

    if (pathname === `/admin/v1/tasks/${DEFAULT_TASK.id}`) {
      await route.fulfill({ json: DEFAULT_TASK_DETAILS })
      return
    }

    if (pathname === `/admin/v1/tasks/${INTERACTIVE_TASK.id}`) {
      await route.fulfill({ json: INTERACTIVE_TASK_DETAILS })
      return
    }

    if (pathname === '/admin/v1/sessions') {
      await route.fulfill({
        json: {
          data: empty
            ? []
            : [
                {
                  id: 'ses-1',
                  application_id: 'app-demo',
                  application: 'Console demo',
                  profile: 'code-agent',
                  engine: 'codex',
                  account_id: 'acct-codex',
                  account: 'Personal Codex',
                  workspace: 'repos/ai-gateway',
                  workspace_writable: true,
                  workspace_copy: true,
                  busy_task_id: null,
                  delete_requested: false,
                  created_at: '2026-12-10T09:00:00Z',
                  last_used_at: '2026-12-10T09:10:00Z',
                },
                {
                  id: 'ses-2',
                  application_id: 'app-demo',
                  application: 'Console demo',
                  profile: 'chat-fast',
                  engine: 'claude_code',
                  workspace: '',
                  delete_requested: false,
                  created_at: '2026-12-10T08:00:00Z',
                  last_used_at: null,
                },
              ],
          limit: 100,
          offset: 0,
        },
      })
      return
    }

    await route.fulfill({
      status: 404,
      json: {
        error: { type: 'not_found', message: `Unmocked route: ${pathname}`, request_id: 'e2e-404', details: null },
      },
    })
  })

  await page.route('**/v1/chat/completions', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'text/event-stream',
      body:
        'data: {"id":"chatcmpl-test","choices":[{"delta":{"content":"Hello from the mocked stream."}}]}\n\n' +
        'data: {"id":"chatcmpl-test","choices":[{"delta":{},"finish_reason":"stop"}]}\n\n' +
        'data: [DONE]\n\n',
    }),
  )

  await page.route('**/v1/images/generations', async (route) => {
    const body = (route.request().postDataJSON() ?? {}) as { prompt?: string }
    if (body.prompt === 'trigger-error') {
      await route.fulfill({
        status: 400,
        json: {
          error: {
            message: 'Provider rejected prompt content',
            type: 'invalid_request_error',
            code: 'content_policy_violation',
          },
        },
      })
      return
    }
    await route.fulfill({
      status: 200,
      json: {
        created: 1765432100,
        data: [
          {
            b64_json: TINY_PNG_B64,
            revised_prompt: 'A sunlit lighthouse overlooking calm cobalt water',
          },
        ],
      },
    })
  })

  await page.route('**/v1/audio/transcriptions', (route) =>
    route.fulfill({
      status: 200,
      json: {
        text: 'Transcribed meeting summary.',
        language: 'en',
        duration: 4.2,
        segments: [{ id: 0, start: 0, end: 4.2, text: 'Transcribed meeting summary.' }],
      },
    }),
  )

  await page.route('**/v1/tasks/*/input', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const segments = url.pathname.split('/')
    const id = segments[segments.length - 2] ?? ''
    const body = (req.postDataJSON() ?? {}) as { text?: string }
    state.taskInputs.push({
      id,
      text: body.text ?? '',
      auth: req.headers()['authorization'] ?? '',
    })
    await route.fulfill({
      status: 202,
      json: { status: 'queued' },
    })
  })

  await page.route('**/v1/tasks', (route) =>
    route.fulfill({
      status: 202,
      json: { id: 'task-1', status: 'queued', profile: 'chat-fast' },
    }),
  )

  await page.route('**/v1/tasks/task-1/events', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'text/event-stream',
      body:
        'event: attempt_started\n' +
        'data: {"engine":"codex","model":"gpt-5-codex","account_id":"acct-codex"}\n\n' +
        'event: delta\n' +
        'data: {"text":"Hello from the mocked task stream."}\n\n' +
        'event: usage\n' +
        'data: {"input_tokens":4,"output_tokens":61}\n\n' +
        'event: succeeded\n' +
        'data: {"text":"Hello from the mocked task stream."}\n\n',
    }),
  )

  await page.route('**/v1/tasks/task-1', (route) =>
    route.fulfill({
      json: {
        id: 'task-1',
        status: 'succeeded',
        duration_ms: 850,
        result: {
          text: 'Hello from the mocked task stream.',
          input_tokens: 4,
          output_tokens: 61,
        },
      },
    }),
  )

  return state
}

test('1. Home shows Get started checklist when empty, and stat cards + chart legend with data', async ({
  page,
}) => {
  await mockApi(page, { empty: true })
  await page.goto('/console/')
  await expect(page.getByText('Get started')).toBeVisible()
  await expect(
    page.getByRole('heading', { name: 'Four steps to your first routed request' }),
  ).toBeVisible()
  await expect(page.getByRole('progressbar', { name: 'Setup progress' })).toHaveAttribute(
    'aria-valuenow',
    '0',
  )

  await mockApi(page, { empty: false })
  await page.goto('/console/')
  await expect(page.getByText('Requests today')).toBeVisible()
  await expect(page.getByText('Success rate')).toBeVisible()
  await expect(page.getByText('Active now')).toBeVisible()
  await expect(page.getByText('Accounts connected')).toBeVisible()
  await expect(page.locator('.recharts-legend-item-text', { hasText: 'Succeeded' })).toBeVisible()
  await expect(page.getByText('Failed', { exact: true })).toBeVisible()
})

test('2. Accounts: device-code connect adds account without reload', async ({
  page,
}) => {
  const state = await mockApi(page, { autoSucceedLogin: true })
  await page.goto('/console/accounts')
  await expect(page.getByRole('link', { name: /Personal Codex/ })).toBeVisible()

  await page.getByRole('button', { name: 'Connect account' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button', { name: /Codex/ }).click()
  await dialog.getByLabel(/Account name/).fill('Work Codex')
  await dialog.getByRole('button', { name: 'Continue' }).click()

  await expect(dialog.getByRole('link', { name: 'Open Codex sign-in' })).toHaveAttribute(
    'href',
    'https://accounts.example.test/device',
  )
  await expect(dialog.getByRole('button', { name: 'Copy link' })).toBeVisible()
  await expect(dialog.getByText('ABCD-EFGH')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Copy code' })).toBeVisible()

  await expect(dialog.getByRole('heading', { name: 'Account connected' })).toBeVisible({
    timeout: 6000,
  })
  await dialog.getByRole('button', { name: 'Done' }).click({ timeout: 8000 })
  await expect(page.getByRole('link', { name: /Work Codex/ })).toBeVisible()
  expect(state.accounts.some((a) => a.name === 'Work Codex')).toBe(true)
})

test('2b. Accounts: cancel at sign-in step cancels login and deletes pending account', async ({
  page,
}) => {
  const state = await mockApi(page, { autoSucceedLogin: false })
  await page.goto('/console/accounts')
  await page.getByRole('button', { name: 'Connect account' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: /Codex/ }).click()
  await dialog.getByLabel(/Account name/).fill('Abandoned Codex')
  await dialog.getByRole('button', { name: 'Continue' }).click()
  await expect(dialog.getByText('ABCD-EFGH')).toBeVisible()

  await dialog.getByRole('button', { name: 'Cancel sign-in' }).click()
  await expect.poll(() => state.cancelledLogins.length).toBe(1)
  await expect.poll(() => state.deletedAccounts.length).toBe(1)
  await expect(page.getByRole('link', { name: /Abandoned Codex/ })).toHaveCount(0)
})

test('2c. Accounts: connects Custom CLI account with No authentication and custom profile target', async ({
  page,
}) => {
  const state = await mockApi(page)
  await page.goto('/console/accounts')
  await page.getByRole('button', { name: 'Connect account' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: /Custom CLI/ }).click()

  await dialog.getByLabel(/Account name/).fill('My Local CLI')
  await expect(dialog.getByRole('radio', { name: 'CLI sign-in' })).toBeVisible()
  await dialog.getByRole('radio', { name: 'No authentication' }).click()
  // Schema-driven config editor starts in Form mode and toggles to JSON mode
  await expect(dialog.getByRole('radiogroup', { name: 'Configuration editor mode' })).toBeVisible()
  await dialog.getByRole('radio', { name: 'JSON' }).click()
  await expect(dialog.getByLabel(/Configuration \(JSON\)/)).toBeVisible()
  await dialog.getByRole('button', { name: 'Continue' }).click()

  await expect(dialog.getByRole('heading', { name: 'Account connected' })).toBeVisible()
  await dialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('link', { name: /My Local CLI/ })).toBeVisible()
  expect(
    state.accounts.some((a) => a.name === 'My Local CLI' && a.engine === 'custom' && a.auth_method === 'none'),
  ).toBe(true)

  // Verify custom engine in Profile target allows free-form model label
  await page.goto('/console/profiles')
  await page.getByRole('button', { name: 'New profile' }).click()
  const sheet = page.getByRole('dialog', { name: 'New profile' })
  await sheet.getByLabel(/Profile name/).fill('custom-agent')
  await sheet.getByRole('combobox', { name: 'Target 1 engine' }).click()
  await page.getByRole('option', { name: 'Custom CLI' }).click()
  await sheet.getByLabel(/Model/).fill('my-agent-v1')
  await sheet.getByRole('button', { name: 'Save profile' }).click()
  await expect(page.getByRole('heading', { level: 2, name: 'custom-agent' })).toBeVisible()
})

test('3. Account detail: models list, refresh models, and remove via confirm dialog', async ({
  page,
}) => {
  const state = await mockApi(page)
  await page.goto('/console/accounts/acct-codex')

  await expect(page.getByRole('heading', { level: 1, name: 'Personal Codex' })).toBeVisible()
  await expect(page.getByText('GPT-5 Codex')).toBeVisible()

  await page.getByRole('button', { name: 'Refresh models' }).click()
  await expect.poll(() => state.refreshedAccountModels).toEqual(['acct-codex'])
  await expect(page.getByText('GPT-5 Codex')).toBeVisible()

  // Edit Personal Codex -> switch auth to API key and check CLI env hint
  await page.getByRole('button', { name: 'Edit' }).click()
  const editSheet = page.getByRole('dialog', { name: 'Edit Personal Codex' })
  await editSheet.getByRole('combobox', { name: 'Authentication' }).click()
  await page.getByRole('option', { name: 'API key' }).click()
  await expect(editSheet.getByText(/OPENAI_API_KEY/)).toBeVisible()
  await editSheet.getByRole('button', { name: 'Cancel' }).click()

  await page.getByRole('button', { name: 'Remove' }).click()
  const confirm = page.getByRole('dialog', { name: 'Remove Personal Codex?' })
  await expect(confirm).toBeVisible()
  await confirm.getByRole('button', { name: 'Remove account' }).click()

  await expect.poll(() => state.deletedAccounts).toEqual(['acct-codex'])
  await expect(page).toHaveURL(/\/console\/accounts$/)
  await expect(page.getByRole('link', { name: /Personal Codex/ })).toHaveCount(0)
})

test('4. Apps: create app, single-reveal key, reload masks prefix, revoke, and access save sends bare array', async ({
  page,
}) => {
  const state = await mockApi(page)
  await page.goto('/console/apps')

  await page.getByRole('button', { name: 'Create app' }).click()
  const createDialog = page.getByRole('dialog', { name: 'Create app' })
  await createDialog.getByLabel(/App name/).fill('Support bot')
  await createDialog.getByRole('button', { name: 'Create app' }).click()

  await expect(page).toHaveURL(/\/console\/apps\/app-new-1$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Support bot' })).toBeVisible()

  // Keys tab: create key with rate limit shows full key once + limit badge, then edit limit
  await page.getByRole('tab', { name: /Keys/ }).click()
  await page.getByLabel('Requests per minute').fill('60')
  await page.getByRole('button', { name: 'Create key' }).first().click()
  const keyDialog = page.getByRole('dialog', { name: 'Copy your new API key' })
  await expect(keyDialog.getByText('gwk_demo_once')).toBeVisible()
  await expect(keyDialog.getByText('60/min')).toBeVisible()
  await keyDialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByText('60/min')).toBeVisible()

  await page.getByRole('button', { name: /Edit rate limit for/ }).click()
  const editLimitDialog = page.getByRole('dialog', { name: /Edit limit for/ })
  await editLimitDialog.getByLabel('Requests per minute').fill('120')
  await editLimitDialog.getByRole('button', { name: 'Save limit' }).click()
  await expect(page.getByText('120/min')).toBeVisible()

  // After reload, only masked prefix is visible
  await page.reload()
  await page.getByRole('tab', { name: /Keys/ }).click()
  await expect(page.getByText('gwk_demo_once')).toHaveCount(0)
  await expect(page.getByText('gwk_demo••••')).toBeVisible()
  await expect(page.getByText('120/min')).toBeVisible()

  // Revoke via confirm dialog
  await page.getByRole('button', { name: 'Revoke' }).click()
  const revokeDialog = page.getByRole('dialog', { name: /Revoke key/ })
  await revokeDialog.getByRole('button', { name: 'Revoke key' }).click()
  await expect.poll(() => state.revokedKeys).toEqual(['key-1'])
  await expect(page.getByText('Revoked', { exact: true })).toBeVisible()

  // Access tab: warns when 0 accounts selected, toggle account shows Save bar and sends bare array
  await page.getByRole('tab', { name: /Access/ }).click()
  await expect(page.getByText(/No accounts are allowed for this app yet/)).toBeVisible()
  await page.getByRole('switch', { name: 'Personal Codex' }).click()
  const saveBar = page.getByRole('region', { name: 'Unsaved access changes' })
  await expect(saveBar).toBeVisible()
  await saveBar.getByRole('button', { name: 'Save changes' }).click()

  await expect.poll(() => state.savedAccountLists).toEqual([
    { appId: 'app-new-1', accountIds: ['acct-codex'] },
  ])

  // Settings tab: configure and remove task webhook
  await page.getByRole('tab', { name: /Settings/ }).click()
  await expect(page.getByText('Not set')).toBeVisible()
  await page.getByLabel('Webhook URL').fill('https://hooks.example.test/gateway')
  await page.getByLabel('Signing secret').fill('super-secret-signing-key-16')
  await page.getByRole('button', { name: 'Save webhook' }).click()
  await expect(page.getByText('Configured', { exact: true })).toBeVisible()
})

test('5. Profiles: picks engine, model option, effort, Fast, shows validation error, then saves', async ({
  page,
}) => {
  const state = await mockApi(page)
  let failOnce = true
  await page.route('**/admin/v1/profiles', async (route) => {
    if (route.request().method() === 'POST' && failOnce) {
      failOnce = false
      await route.fulfill({
        status: 400,
        json: {
          error: {
            type: 'validation_error',
            message: 'Invalid target configuration',
            request_id: 'req-val-1',
            details: [
              {
                field: 'targets[0].model',
                message: 'Model gpt-6-luna is unavailable for this account',
              },
            ],
          },
        },
      })
      return
    }
    await route.fallback()
  })

  await page.goto('/console/profiles')
  await page.getByRole('button', { name: 'New profile' }).click()

  const sheet = page.getByRole('dialog', { name: 'New profile' })
  await sheet.getByLabel(/Profile name/).fill('code-fast')

  await sheet.getByRole('combobox', { name: 'Target 1 engine' }).click()
  await page.getByRole('option', { name: 'Codex' }).click()

  await sheet.getByRole('combobox', { name: 'Target 1 model' }).click()
  await expect(page.getByRole('option', { name: /GPT-6-Luna/ })).toBeVisible()
  await page.getByRole('option', { name: /GPT-6-Luna/ }).click()

  await sheet
    .getByRole('radiogroup', { name: 'Target 1 effort' })
    .getByRole('radio', { name: 'high' })
    .click()
  await sheet
    .getByRole('radiogroup', { name: 'Target 1 speed' })
    .getByRole('radio', { name: 'Fast' })
    .click()

  await sheet.getByRole('button', { name: 'Save profile' }).click()
  await expect(
    sheet.getByText('Model gpt-6-luna is unavailable for this account'),
  ).toBeVisible()

  await sheet.getByRole('button', { name: 'Save profile' }).click()
  await expect
    .poll(() => (state.savedProfiles[0] as { targets?: unknown[] } | undefined)?.targets?.[0])
    .toMatchObject({
      engine: 'codex',
      model: 'gpt-6-luna',
      effort: 'high',
      speed: 'fast',
    })
  await expect(page.getByRole('heading', { level: 2, name: 'code-fast' })).toBeVisible()
  expect((state.savedProfiles[0] as { policy?: unknown }).policy).toBeUndefined()

  // Edit profile to configure Policy (sandbox + allowed tools)
  await page.getByRole('button', { name: 'Edit code-fast' }).click()
  const editSheet = page.getByRole('dialog', { name: 'Edit code-fast' })
  await editSheet.getByRole('combobox', { name: 'Sandbox' }).click()
  await page.getByRole('option', { name: 'read-only' }).click()
  await editSheet.getByLabel('Allowed tools').fill('Read, Glob, Grep')
  await editSheet.getByRole('button', { name: 'Save profile' }).click()

  await expect
    .poll(() => (state.savedProfiles[1] as { policy?: unknown } | undefined)?.policy)
    .toEqual({ sandbox: 'read-only', allowed_tools: ['Read', 'Glob', 'Grep'] })
  await expect(page.getByText('read-only · Read, Glob, Grep')).toBeVisible()

  // Verify System -> Sessions shows workspace path/none and mode badge
  await page.goto('/console/system?tab=sessions')
  await expect(page.getByText('repos/ai-gateway')).toBeVisible()
  await expect(page.getByText('copy', { exact: true })).toBeVisible()
  await expect(page.getByText('Workspace: none')).toBeVisible()

  // Verify System -> Logs streams filtered entries and Settings displays log config
  await page.getByRole('tab', { name: 'Logs' }).click()
  await expect(page.getByText('gateway listening on :8080')).toBeVisible()
  await expect(page.getByText('rate limit backoff scheduled')).toBeVisible()
  await expect(page.getByText('streamed worker tick')).toBeVisible()
  await page.getByRole('combobox', { name: 'Service filter' }).click()
  await page.getByRole('option', { name: 'worker', exact: true }).click()
  await expect(page.getByText('rate limit backoff scheduled')).toBeVisible()
  await expect(page.getByText('gateway listening on :8080')).not.toBeVisible()

  await page.getByRole('tab', { name: 'Settings' }).click()
  await expect(page.getByText('/var/lib/gw/clis')).toBeVisible()
  await expect(page.getByText('168h')).toBeVisible()
})

test('6. Playground: sends prompt and shows streamed answer + inspector routing details', async ({
  page,
}) => {
  await mockApi(page)
  await page.goto('/console/playground')

  await page.getByRole('combobox', { name: 'App' }).click()
  await page.getByRole('option', { name: 'Console demo' }).click()

  await page.getByRole('combobox', { name: 'Profile' }).click()
  await page.getByRole('option', { name: 'chat-fast' }).click()

  await page.getByLabel(/Paste a key for this app/).fill('gwk_test_key')
  await page.getByRole('radio', { name: 'Agent task' }).click()
  await page.getByLabel('Prompt').fill('Inspect this task')
  await page.getByRole('button', { name: 'Run task' }).click()

  await expect(page.getByText('Hello from the mocked task stream.', { exact: true })).toBeVisible()

  const inspector = page.getByRole('complementary', { name: 'Run details' })
  await expect(inspector).toContainText('Codex')
  await expect(inspector).toContainText('gpt-5-codex')
  await expect(inspector).toContainText('Personal Codex')
  await expect(inspector).toContainText('4 in / 61 out')

  // Media mode: image generation, provider error passthrough, and audio transcription
  await page.getByRole('radio', { name: 'Media' }).click()
  await page.getByLabel('Image prompt').fill('Lighthouse at sunset')
  await page.getByRole('button', { name: 'Generate image' }).click()
  await expect(page.getByText(/Revised prompt: A sunlit lighthouse overlooking calm cobalt water/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Download' })).toBeVisible()

  await page.getByLabel('Image prompt').fill('trigger-error')
  await page.getByRole('button', { name: 'Generate image' }).click()
  await expect(page.getByText('Provider rejected prompt content', { exact: true })).toBeVisible()
  await expect(page.getByText('Provider error payload')).toBeVisible()

  await page.getByRole('radio', { name: 'Audio transcription' }).click()
  await page.getByLabel('Audio file').setInputFiles({
    name: 'standup.wav',
    mimeType: 'audio/wav',
    buffer: Buffer.from('RIFFdemoWAVEfmt '),
  })
  await page.getByRole('button', { name: 'Transcribe audio' }).click()
  await expect(page.getByText('Transcribed meeting summary.', { exact: true }).first()).toBeVisible()
  await expect(page.getByRole('button', { name: 'Copy transcript' })).toBeVisible()
})

test('7. Activity: filter chips update query params and row opens task trace with Request, Timeline, Response', async ({
  page,
}) => {
  const state = await mockApi(page)
  await page.goto('/console/activity')

  // Requests kind filter: Images -> inspect thumbnail in detail sheet
  await page.getByRole('combobox', { name: 'Kind filter' }).click()
  await page.getByRole('option', { name: 'Images' }).click()
  await expect(page.getByRole('button', { name: /media-studio request/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /chat-fast request/ })).not.toBeVisible()
  await page.getByRole('button', { name: /media-studio request/ }).click()
  const reqDialog = page.getByRole('dialog')
  await expect(reqDialog.getByText('Warm coastal lighthouse')).toBeVisible()
  await reqDialog.getByRole('button', { name: 'Close' }).click()

  await page.getByRole('tab', { name: 'Agent tasks' }).click()
  await page.getByRole('combobox', { name: 'Status filter' }).click()
  await page.getByRole('option', { name: 'Succeeded' }).click()
  await page.getByRole('combobox', { name: 'Application filter' }).click()
  await page.getByRole('option', { name: 'Console demo' }).click()

  await expect
    .poll(() =>
      state.taskQueries.some(
        (q) => q.get('status') === 'succeeded' && q.get('application') === 'app-demo',
      ),
    )
    .toBe(true)

  await page.getByRole('link', { name: /chat-fast task, succeeded, Console demo/ }).click()
  await expect(page).toHaveURL(/\/console\/activity\/tasks\/task-admin-1(\?.*)?$/)

  // Header shows resolved account name + copyable ID
  await expect(page.getByText('Personal Codex').first()).toBeVisible()
  await expect(page.getByRole('button', { name: 'Copy account ID' })).toBeVisible()

  await expect(page.getByRole('heading', { name: 'Request' })).toBeVisible()
  await expect(page.getByText('Explain this request')).toBeVisible()

  await expect(page.getByRole('heading', { name: 'Timeline' })).toBeVisible()
  await expect(
    page.getByText('Attempt 1 started · Codex · gpt-6.2-sol · Personal Codex'),
  ).toBeVisible()
  await expect(page.getByText('high effort')).toBeVisible()
  await expect(page.getByText('Fast', { exact: true })).toBeVisible()
  await expect(page.getByText('+1.0 s')).toBeVisible()
  await expect(page.getByText('Tool call · Bash')).toBeVisible()
  await expect(page.getByText('ls -la', { exact: true })).toBeVisible()
  await expect(page.getByText('Tool result · Bash')).toBeVisible()
  await expect(page.getByText('exit 0')).toBeVisible()
  await expect(page.getByText(/README\.md/).first()).toBeVisible()
  await expect(page.getByText('Reasoning').first()).toBeVisible()

  await expect(page.getByRole('heading', { name: 'Response' })).toBeVisible()
  await expect(page.getByText('The final answer is 42.')).toBeVisible()

  // Usage tab -> By profile -> View requests drill-down
  await page.getByRole('button', { name: 'Back' }).click()
  await page.getByRole('tab', { name: 'Usage' }).click()
  await expect(page.getByRole('heading', { name: 'By profile' })).toBeVisible()
  await expect(page.getByText('rag-answer')).toBeVisible()
  await expect(page.getByText('97.5%')).toBeVisible()
  await expect(page.getByText('$12.40')).toBeVisible()
  await page.getByRole('button', { name: 'View requests' }).first().click()
  await expect
    .poll(() => state.requestQueries.some((q) => q.get('profile') === 'rag-answer'))
    .toBe(true)

  // Interactive task detail shows question event and submits reply via POST /v1/tasks/{id}/input
  await page.goto(`/console/activity/tasks/${INTERACTIVE_TASK.id}`)
  await expect(page.getByText('Agent question')).toBeVisible()
  await expect(page.getByText('Approve running migration?', { exact: true })).toBeVisible()
  await page.getByLabel('App API key').fill('gwk_demo_key_123')
  await page.getByLabel('Answer').fill('yes')
  await page.getByRole('button', { name: 'Send input' }).click()
  await expect
    .poll(() => state.taskInputs)
    .toEqual([
      {
        id: INTERACTIVE_TASK.id,
        text: 'yes',
        auth: 'Bearer gwk_demo_key_123',
      },
    ])
})

test('8. Command palette: Ctrl+K opens, typing profiles and Enter navigates to Profiles', async ({
  page,
}) => {
  await mockApi(page)
  await page.goto('/console/')
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()

  await page.keyboard.press('Control+k')
  const palette = page.getByRole('dialog', { name: 'Command palette' })
  await expect(palette).toBeVisible()

  const input = palette.getByPlaceholder('Jump to a page, run an action, or switch theme…')
  await input.fill('profiles')
  await input.press('Enter')

  await expect(page).toHaveURL(/\/console\/profiles$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Profiles' })).toBeVisible()
})

test('9. Theme: toggling to light sets data-theme="light" and persists after reload', async ({
  page,
}) => {
  await mockApi(page)
  await page.goto('/console/')
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()

  const themeButton = page.getByRole('button', { name: /^Theme:/ })
  const initialLabel = await themeButton.getAttribute('aria-label')
  if (initialLabel?.includes('Switch to dark')) {
    await themeButton.click()
  }
  await page.getByRole('button', { name: /Switch to light/ }).click()

  await expect
    .poll(() => page.evaluate(() => document.documentElement.getAttribute('data-theme')))
    .toBe('light')

  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
  await expect
    .poll(() => page.evaluate(() => document.documentElement.getAttribute('data-theme')))
    .toBe('light')
})

test('10. Captures screenshots of all 7 pages in light and dark themes at 1280x800', async ({
  page,
}) => {
  await mkdir(screenshotsDir, { recursive: true })
  await page.setViewportSize({ width: 1280, height: 800 })
  await mockApi(page)

  const pages: readonly { name: string; url: string; readyText: string }[] = [
    { name: 'home', url: '/console/', readyText: 'Requests today' },
    { name: 'accounts', url: '/console/accounts', readyText: 'Personal Codex' },
    { name: 'apps', url: '/console/apps', readyText: 'Console demo' },
    { name: 'profiles', url: '/console/profiles', readyText: 'chat-fast' },
    { name: 'playground', url: '/console/playground', readyText: 'Ready when you are' },
    { name: 'activity', url: '/console/activity', readyText: 'Console demo' },
    { name: 'system', url: '/console/system', readyText: 'Installed v0.175.0' },
  ]

  await page.goto('/console/')
  for (const theme of ['light', 'dark'] as const) {
    for (const screen of pages) {
      await page.evaluate((t) => localStorage.setItem('gateway.theme', t), theme)
      await page.goto(screen.url)
      await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible()
      await expect(page.getByText(screen.readyText).first()).toBeVisible()
      await page.screenshot({
        path: path.join(screenshotsDir, `${screen.name}-${theme}.png`),
        fullPage: true,
      })
    }
  }
})

test('11. Enterprise auth gate: break-glass admin login unlocks console and displays role', async ({
  page,
}) => {
  await mockApi(page, { unauthenticated: true })
  await page.goto('/console/')
  await expect(page.getByRole('button', { name: /Sign in with SSO/i })).toBeVisible()
  await page.getByRole('button', { name: /Use break-glass admin token/i }).click()
  await expect(page.getByLabel(/Break-glass admin token/i)).toBeVisible()
  await page.getByLabel(/Break-glass admin token/i).fill('e2e-break-glass')
  await page.getByRole('button', { name: 'Continue' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
  await page.getByRole('button', { name: 'Admin menu' }).click()
  await expect(page.getByText('operator@example.test').first()).toBeVisible()
})

test('12. System Observability, HA Workers, and Audit log tabs render metrics and entries', async ({
  page,
}) => {
  await mockApi(page)
  await page.goto('/console/system')
  await expect(page.getByText('worker-alpha').first()).toBeVisible()
  await expect(page.getByRole('tab', { name: /Observability/i })).toBeVisible()
  await page.getByRole('tab', { name: /Observability/i }).click()
  await expect(page.getByText('920 ms / 180 ms')).toBeVisible()
  await page.getByRole('tab', { name: 'Audit' }).click()
  await expect(page.getByText('Application created')).toBeVisible()
})

test('13. App Webhooks rotation, Workspace Access panel, and Usage Model Prices modal work', async ({
  page,
}) => {
  await mockApi(page)
  await page.goto('/console/apps/app-demo?tab=webhooks')
  await expect(page.getByText('wk-1')).toBeVisible()
  await expect(page.getByText('HTTP 400 Bad Request')).toBeVisible()
  await page.getByRole('button', { name: /Rotate secret/i }).click()
  const confirmDialog = page.getByRole('dialog', { name: /Rotate webhook signing secret\?/i })
  await expect(confirmDialog).toBeVisible()
  await confirmDialog.getByRole('button', { name: /Rotate secret/i }).click()
  await expect(page.getByText('rotated-webhook-secret-once-revealed').first()).toBeVisible()

  await page.goto('/console/apps/app-demo?tab=settings')
  await expect(page.getByText(/Workspace access/i).first()).toBeVisible()

  await page.goto('/console/activity')
  await page.getByRole('tab', { name: 'Usage' }).click()
  await page.getByRole('button', { name: 'Model prices' }).click()
  await expect(page.getByText('gpt-4o-mini')).toBeVisible()
})
