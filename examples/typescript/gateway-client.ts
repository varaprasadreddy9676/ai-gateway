/**
 * Dependency-free ai-gateway client for Node 22+ (uses global fetch, FormData, Blob, crypto).
 *
 * Covers:
 * - Application key authentication (Authorization: Bearer gwk_...)
 * - Health & readiness probes (/healthz, /readyz)
 * - Profile discovery & capabilities (/v1/models, /v1/profiles/{profile}/capabilities)
 * - Task submission with Idempotency-Key, ?wait=0..120, recovery on interruption, polling, SSE events, cancellation
 * - Input file upload/lookup/download/deletion (/v1/files*) & task artifacts (/v1/tasks/{id}/artifacts)
 * - Read-only isolated source workspaces with source_revision
 * - Structured output (output_schema)
 * - Multi-turn sessions (/v1/sessions, /v1/sessions/{id}/messages)
 * - Rate limits (HTTP 429 Retry-After + task.error.retry_after_seconds) & typed TaskErrorBody
 */

export type TaskStatus =
  | "queued"
  | "running"
  | "succeeded"
  | "failed"
  | "timed_out"
  | "cancelled"
  | "canceled";

export type WorkspaceMode =
  | "none"
  | "direct_write"
  | "isolated_readonly"
  | "isolated_copy"
  | "isolated_build";

export type TaskErrorCode =
  | "timeout"
  | "cancelled"
  | "workspace_error"
  | "rate_limited"
  | "auth"
  | "invalid_request"
  | "invalid_output"
  | "engine"
  | "unknown"
  | "input_unavailable"
  | "profile_unavailable"
  | "session_account_unavailable"
  | "no_eligible_account"
  | "worker_lost";

export type TaskErrorStage =
  | "routing"
  | "input_preparation"
  | "workspace_preparation"
  | "request_validation"
  | "engine_execution"
  | "output_validation";

export interface InlineFile {
  name: string;
  text: string;
}

export interface TaskInput {
  instructions: string;
  workspace?: string;
  workspace_mode?: WorkspaceMode;
  source_revision?: string;
  workspace_revision?: string;
  workspace_write?: boolean;
  workspace_copy?: boolean;
  file_ids?: string[];
  files?: InlineFile[];
}

export interface SubmitTaskRequest {
  profile: string;
  input: TaskInput;
  output_schema?: unknown;
  session_id?: string;
}

export interface SendSessionMessageRequest {
  input: TaskInput;
  output_schema?: unknown;
}

export interface TaskArtifact {
  name: string;
  size: number;
}

export interface TaskResult<TStructured = unknown> {
  text: string;
  session_id?: string;
  structured?: TStructured;
  input_tokens?: number;
  output_tokens?: number;
  cached_input_tokens?: number;
  reasoning_tokens?: number;
  files?: TaskArtifact[];
  files_truncated?: boolean;
  session_continuity?: "native" | "reconstructed";
}

export interface TaskErrorBody {
  error_code?: TaskErrorCode | (string & {});
  type?: string;
  stage?: TaskErrorStage | (string & {});
  message: string;
  retryable?: boolean;
  recovery?: string;
  request_id?: string;
  engine?: string;
  exit_code?: number;
  retry_after_seconds?: number;
  retry_after_source?: "gateway_cooldown" | (string & {});
}

export interface Task<TStructured = unknown> {
  id: string;
  profile: string;
  status: TaskStatus;
  input: TaskInput & {
    uploaded_files?: UploadedFile[];
    file_ids?: string[];
  };
  created_at: string;
  attempt: number;
  session_id?: string;
  engine?: string;
  started_at?: string;
  finished_at?: string;
  result?: TaskResult<TStructured>;
  error?: TaskErrorBody;
}

export interface UploadedFile {
  id: string;
  name: string;
  size: number;
}

export interface FileMetadata {
  id: string;
  application_id?: string;
  task_id?: string | null;
  kind?: "input" | "artifact";
  name: string;
  size: number;
  sha256?: string;
  content_type?: string;
  created_at?: string;
  expires_at?: string;
}

export interface CreateSessionRequest {
  profile: string;
  workspace?: string;
  workspace_write?: boolean;
  workspace_copy?: boolean;
}

export interface CreateSessionResponse {
  id: string;
}

export interface SessionTurn {
  task_id: string;
  sequence: number;
  status: string;
  instructions: string;
  text?: string;
  created_at: string;
}

export interface SessionDetails {
  id: string;
  profile: string;
  engine: string;
  account_id?: string | null;
  agent_session_id?: string | null;
  workspace?: string;
  workspace_writable?: boolean;
  workspace_copy?: boolean;
  created_at: string;
  last_used_at?: string | null;
  context_version: number;
  turns: SessionTurn[];
}

export interface DeleteSessionResult {
  status: "deleting" | "deleted";
}

export interface EngineCapabilities {
  structuredOutput: boolean;
  tools: boolean;
  vision: boolean;
  sessions: boolean;
  interactiveInput: boolean;
  workspaceWrite: boolean;
  reasoningEffort: boolean;
  maxContextTokens?: number;
  maxOutputTokens?: number;
  speed?: boolean;
}

export interface ModelItem {
  id: string;
  object: "model";
  owned_by: "ai-gateway";
  capabilities?: EngineCapabilities;
}

export interface ModelListResponse {
  object: "list";
  data: ModelItem[];
}

export type TargetStatus =
  | "available"
  | "disabled"
  | "health_down"
  | "credentials_missing"
  | "cooldown"
  | "at_capacity";

export interface TargetCapability {
  engine: string;
  model: string;
  status: TargetStatus | (string & {});
  cooldown_until?: string;
  capabilities: EngineCapabilities;
}

export interface ProfileCapabilitiesResponse {
  profile: string;
  available: boolean;
  timeout_seconds: number;
  targets: TargetCapability[];
  limits: {
    inline_files_bytes: number;
    file_bytes: number;
    task_input_bytes: number;
  };
}

export interface APIErrorPayload {
  type: string;
  message: string;
  request_id: string;
  details: unknown;
}

export interface ErrorEnvelope {
  error: APIErrorPayload;
}

export interface TaskEvent {
  id: string;
  event: string;
  data: unknown;
  rawData: string;
}

export interface HealthResponse {
  status: string;
}

export interface ReadyResponse {
  status: string;
  checks: Record<string, string>;
}

export interface GatewayClientOptions {
  baseUrl: string;
  apiKey: string;
  fetch?: typeof globalThis.fetch;
  defaultHeaders?: Record<string, string>;
}

export interface SubmitTaskOptions {
  waitSeconds?: number;
  idempotencyKey?: string;
  clientRequestId?: string;
  signal?: AbortSignal;
}

export interface PollTaskOptions {
  intervalMs?: number;
  timeoutMs?: number;
  maxRateLimitRetries?: number;
  signal?: AbortSignal;
}

export interface SubmitAndWaitOptions extends SubmitTaskOptions {
  pollIntervalMs?: number;
  totalTimeoutMs?: number;
  maxSubmitRetries?: number;
}

export interface StreamEventsOptions {
  lastEventId?: string | number;
  cursor?: number;
  signal?: AbortSignal;
}

export interface UploadFileInput {
  name: string;
  content: Blob | Uint8Array | ArrayBuffer | string;
  contentType?: string;
}

/**
 * Thrown when an HTTP request returns the gateway's JSON error envelope (4xx/5xx)
 * or an unexpected non-2xx HTTP status.
 */
export class GatewayApiError extends Error {
  readonly status: number;
  readonly type: string;
  readonly requestId: string;
  readonly details: unknown;
  readonly retryAfterSeconds: number | undefined;

  constructor(
    status: number,
    payload: APIErrorPayload,
    retryAfterSeconds?: number,
  ) {
    super(`${payload.type} (${status}): ${payload.message}`);
    this.name = "GatewayApiError";
    this.status = status;
    this.type = payload.type;
    this.requestId = payload.request_id;
    this.details = payload.details;
    this.retryAfterSeconds = retryAfterSeconds;
  }

  get isRateLimited(): boolean {
    return this.status === 429 && this.type === "rate_limited";
  }

  get isBudgetExceeded(): boolean {
    return this.status === 429 && this.type === "budget_exceeded";
  }
}

/**
 * Thrown by helpers when a task reaches a terminal non-succeeded state
 * (failed, timed_out, cancelled, canceled).
 */
export class GatewayTaskError extends Error {
  readonly task: Task;
  readonly taskError: TaskErrorBody | undefined;

  constructor(task: Task) {
    const code = task.error?.error_code ?? task.error?.type ?? task.status;
    const msg = task.error?.message ?? `task ended with status ${task.status}`;
    super(`Task ${task.id} ${task.status} (${code}): ${msg}`);
    this.name = "GatewayTaskError";
    this.task = task;
    this.taskError = task.error;
  }

  get errorCode(): string {
    return this.taskError?.error_code ?? this.taskError?.type ?? this.task.status;
  }

  get retryable(): boolean {
    return this.taskError?.retryable === true;
  }

  get retryAfterSeconds(): number | undefined {
    return this.taskError?.retry_after_seconds;
  }
}

export function isTerminalTaskStatus(status: TaskStatus | string): boolean {
  return (
    status === "succeeded" ||
    status === "failed" ||
    status === "timed_out" ||
    status === "cancelled" ||
    status === "canceled"
  );
}

export class GatewayClient {
  private readonly baseUrl: string;
  private readonly apiKey: string;
  private readonly fetchImpl: typeof globalThis.fetch;
  private readonly defaultHeaders: Record<string, string>;

  constructor(options: GatewayClientOptions) {
    if (!options.baseUrl) {
      throw new Error("baseUrl is required");
    }
    if (!options.apiKey.startsWith("gwk_") || options.apiKey.length < 12) {
      throw new Error("apiKey must be an application key starting with gwk_");
    }
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.apiKey = options.apiKey;
    this.fetchImpl = options.fetch ?? globalThis.fetch;
    this.defaultHeaders = options.defaultHeaders ?? {};
  }

  // ---- Operations probes (unauthenticated) ----

  async healthz(signal?: AbortSignal): Promise<HealthResponse> {
    return this.requestJSON<HealthResponse>("GET", "/healthz", {
      auth: false,
      signal,
    });
  }

  async readyz(signal?: AbortSignal): Promise<ReadyResponse> {
    return this.requestJSON<ReadyResponse>("GET", "/readyz", {
      auth: false,
      signal,
    });
  }

  // ---- Capabilities & models ----

  async listModels(signal?: AbortSignal): Promise<ModelListResponse> {
    return this.requestJSON<ModelListResponse>("GET", "/v1/models", { signal });
  }

  async getProfileCapabilities(
    profile: string,
    signal?: AbortSignal,
  ): Promise<ProfileCapabilitiesResponse> {
    return this.requestJSON<ProfileCapabilitiesResponse>(
      "GET",
      `/v1/profiles/${encodeURIComponent(profile)}/capabilities`,
      { signal },
    );
  }

  // ---- Files & artifacts ----

  async uploadFiles(
    files: UploadFileInput[],
    signal?: AbortSignal,
  ): Promise<UploadedFile[]> {
    if (files.length === 0) {
      throw new Error("at least one file is required");
    }
    const form = new FormData();
    for (const file of files) {
      const part: BlobPart =
        file.content instanceof Uint8Array
          ? new Uint8Array(file.content)
          : file.content;
      const blob =
        part instanceof Blob
          ? part
          : new Blob([part], {
              type: file.contentType ?? "application/octet-stream",
            });
      form.append("files", blob, file.name);
    }
    return this.requestJSON<UploadedFile[]>("POST", "/v1/files", {
      body: form,
      signal,
    });
  }

  async getFile(fileId: string, signal?: AbortSignal): Promise<FileMetadata> {
    return this.requestJSON<FileMetadata>(
      "GET",
      `/v1/files/${encodeURIComponent(fileId)}`,
      { signal },
    );
  }

  async downloadFile(fileId: string, signal?: AbortSignal): Promise<Uint8Array> {
    const res = await this.rawRequest(
      "GET",
      `/v1/files/${encodeURIComponent(fileId)}/content`,
      { signal },
    );
    const buf = await res.arrayBuffer();
    return new Uint8Array(buf);
  }

  async deleteFile(fileId: string, signal?: AbortSignal): Promise<void> {
    await this.rawRequest("DELETE", `/v1/files/${encodeURIComponent(fileId)}`, {
      signal,
    });
  }

  async listTaskArtifacts(
    taskId: string,
    signal?: AbortSignal,
  ): Promise<FileMetadata[]> {
    return this.requestJSON<FileMetadata[]>(
      "GET",
      `/v1/tasks/${encodeURIComponent(taskId)}/artifacts`,
      { signal },
    );
  }

  // ---- Tasks ----

  async submitTask<TStructured = unknown>(
    request: SubmitTaskRequest,
    options: SubmitTaskOptions = {},
  ): Promise<Task<TStructured>> {
    const path = this.taskSubmitPath("/v1/tasks", options.waitSeconds);
    const headers: Record<string, string> = {};
    if (options.idempotencyKey) {
      headers["Idempotency-Key"] = options.idempotencyKey;
    }
    if (options.clientRequestId) {
      headers["X-Client-Request-ID"] = options.clientRequestId;
    }
    return this.requestJSON<Task<TStructured>>("POST", path, {
      json: request,
      headers,
      signal: options.signal,
    });
  }

  async getTask<TStructured = unknown>(
    taskId: string,
    signal?: AbortSignal,
  ): Promise<Task<TStructured>> {
    return this.requestJSON<Task<TStructured>>(
      "GET",
      `/v1/tasks/${encodeURIComponent(taskId)}`,
      { signal },
    );
  }

  /**
   * Idempotent cancel: returns 200 OK with the Task whether it was active
   * (transitioned to "cancelled") or already terminal.
   */
  async cancelTask<TStructured = unknown>(
    taskId: string,
    signal?: AbortSignal,
  ): Promise<Task<TStructured>> {
    return this.requestJSON<Task<TStructured>>(
      "POST",
      `/v1/tasks/${encodeURIComponent(taskId)}/cancel`,
      { signal },
    );
  }

  /**
   * Sends a single line of input to a running interactive custom-engine task.
   */
  async sendTaskInput(
    taskId: string,
    text: string,
    signal?: AbortSignal,
  ): Promise<{ status: string }> {
    return this.requestJSON<{ status: string }>(
      "POST",
      `/v1/tasks/${encodeURIComponent(taskId)}/input`,
      { json: { text }, signal },
    );
  }

  /**
   * Polls GET /v1/tasks/{id} until the task reaches a terminal state.
   * Retries transient 5xx, 429 rate-limit, and network errors up to maxRateLimitRetries.
   */
  async pollTask<TStructured = unknown>(
    taskId: string,
    options: PollTaskOptions = {},
  ): Promise<Task<TStructured>> {
    const intervalMs = options.intervalMs ?? 1_000;
    const timeoutMs = options.timeoutMs ?? 600_000;
    const maxRetries = options.maxRateLimitRetries ?? 5;
    const deadline = Date.now() + timeoutMs;
    let transientErrors = 0;

    for (;;) {
      let task: Task<TStructured>;
      try {
        task = await this.getTask<TStructured>(taskId, options.signal);
        transientErrors = 0;
      } catch (err) {
        const retryWaitMs = this.computeRetryDelayMs(err, transientErrors);
        transientErrors++;
        if (
          transientErrors > maxRetries ||
          retryWaitMs === null ||
          Date.now() + retryWaitMs >= deadline
        ) {
          throw err;
        }
        await sleep(retryWaitMs, options.signal);
        continue;
      }
      if (isTerminalTaskStatus(task.status)) {
        return task;
      }
      if (Date.now() >= deadline) {
        throw new Error(
          `Timed out polling task ${taskId} after ${timeoutMs}ms (last status: ${task.status})`,
        );
      }
      await sleep(Math.min(intervalMs, Math.max(50, deadline - Date.now())), options.signal);
    }
  }

  /**
   * Submits a task with a stable Idempotency-Key (retrying interrupted or 429 submissions
   * safely with the same key) and polls until completion.
   */
  async submitAndWait<TStructured = unknown>(
    request: SubmitTaskRequest,
    options: SubmitAndWaitOptions = {},
  ): Promise<Task<TStructured>> {
    const idempotencyKey = options.idempotencyKey ?? crypto.randomUUID();
    const maxSubmitRetries = options.maxSubmitRetries ?? 5;
    const totalTimeoutMs = options.totalTimeoutMs ?? 600_000;
    const deadline = Date.now() + totalTimeoutMs;

    let task: Task<TStructured> | undefined;
    for (let attempt = 0; attempt <= maxSubmitRetries; attempt++) {
      try {
        task = await this.submitTask<TStructured>(request, {
          ...options,
          idempotencyKey,
        });
        break;
      } catch (err) {
        const retryWaitMs = this.computeRetryDelayMs(err, attempt);
        if (
          attempt >= maxSubmitRetries ||
          retryWaitMs === null ||
          Date.now() + retryWaitMs >= deadline
        ) {
          throw err;
        }
        await sleep(retryWaitMs, options.signal);
      }
    }
    if (!task) {
      throw new Error("Task submission did not return a task");
    }
    if (isTerminalTaskStatus(task.status)) {
      return task;
    }
    return this.pollTask<TStructured>(task.id, {
      intervalMs: options.pollIntervalMs ?? 1_000,
      timeoutMs: Math.max(1_000, deadline - Date.now()),
      signal: options.signal,
    });
  }

  /**
   * Streams SSE events from GET /v1/tasks/{id}/events.
   * Pass lastEventId or cursor to resume after a dropped connection.
   */
  async *streamTaskEvents(
    taskId: string,
    options: StreamEventsOptions = {},
  ): AsyncGenerator<TaskEvent, void, undefined> {
    const query =
      options.cursor !== undefined
        ? `?cursor=${encodeURIComponent(String(options.cursor))}`
        : "";
    const headers: Record<string, string> = {
      Accept: "text/event-stream",
    };
    if (options.lastEventId !== undefined) {
      headers["Last-Event-ID"] = String(options.lastEventId);
    }

    const res = await this.rawRequest(
      "GET",
      `/v1/tasks/${encodeURIComponent(taskId)}/events${query}`,
      { headers, signal: options.signal },
    );
    if (!res.body) {
      return;
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    let eventId = "";
    let eventName = "message";
    let dataLines: string[] = [];

    const flush = (): TaskEvent | null => {
      if (dataLines.length === 0 && eventId === "") {
        return null;
      }
      const rawData = dataLines.join("\n");
      let parsed: unknown = rawData;
      try {
        parsed = rawData ? JSON.parse(rawData) : null;
      } catch {
        parsed = rawData;
      }
      const ev: TaskEvent = {
        id: eventId,
        event: eventName || "message",
        data: parsed,
        rawData,
      };
      eventId = "";
      eventName = "message";
      dataLines = [];
      return ev;
    };

    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) {
          break;
        }
        buffer += decoder.decode(value, { stream: true });
        for (;;) {
          const nl = buffer.indexOf("\n");
          if (nl === -1) {
            break;
          }
          const line = buffer.slice(0, nl).replace(/\r$/, "");
          buffer = buffer.slice(nl + 1);
          if (line === "") {
            const ev = flush();
            if (ev) {
              yield ev;
            }
            continue;
          }
          if (line.startsWith(":")) {
            continue;
          }
          const colon = line.indexOf(":");
          const field = colon === -1 ? line : line.slice(0, colon);
          const val =
            colon === -1
              ? ""
              : line.slice(colon + 1).replace(/^ /, "");
          if (field === "id") {
            eventId = val;
          } else if (field === "event") {
            eventName = val;
          } else if (field === "data") {
            dataLines.push(val);
          }
        }
      }
      const tail = flush();
      if (tail) {
        yield tail;
      }
    } finally {
      reader.releaseLock();
    }
  }

  // ---- Sessions ----

  async createSession(
    request: CreateSessionRequest,
    signal?: AbortSignal,
  ): Promise<CreateSessionResponse> {
    return this.requestJSON<CreateSessionResponse>("POST", "/v1/sessions", {
      json: request,
      signal,
    });
  }

  async getSession(
    sessionId: string,
    signal?: AbortSignal,
  ): Promise<SessionDetails> {
    return this.requestJSON<SessionDetails>(
      "GET",
      `/v1/sessions/${encodeURIComponent(sessionId)}`,
      { signal },
    );
  }

  /**
   * Appends a turn to an existing session via POST /v1/sessions/{id}/messages.
   * Do not include `profile` or `session_id` in the body; the gateway binds them
   * from the session.
   */
  async sendSessionMessage<TStructured = unknown>(
    sessionId: string,
    request: SendSessionMessageRequest,
    options: SubmitTaskOptions = {},
  ): Promise<Task<TStructured>> {
    const path = this.taskSubmitPath(
      `/v1/sessions/${encodeURIComponent(sessionId)}/messages`,
      options.waitSeconds,
    );
    const headers: Record<string, string> = {};
    if (options.idempotencyKey) {
      headers["Idempotency-Key"] = options.idempotencyKey;
    }
    if (options.clientRequestId) {
      headers["X-Client-Request-ID"] = options.clientRequestId;
    }
    return this.requestJSON<Task<TStructured>>("POST", path, {
      json: request,
      headers,
      signal: options.signal,
    });
  }

  async deleteSession(
    sessionId: string,
    signal?: AbortSignal,
  ): Promise<DeleteSessionResult> {
    const res = await this.rawRequest(
      "DELETE",
      `/v1/sessions/${encodeURIComponent(sessionId)}`,
      { signal },
    );
    if (res.status === 204) {
      return { status: "deleted" };
    }
    return (await res.json()) as DeleteSessionResult;
  }

  // ---- Internal transport helpers ----

  private taskSubmitPath(basePath: string, waitSeconds?: number): string {
    if (waitSeconds === undefined) {
      return basePath;
    }
    if (!Number.isInteger(waitSeconds) || waitSeconds < 0 || waitSeconds > 120) {
      throw new Error("waitSeconds must be an integer between 0 and 120");
    }
    return `${basePath}?wait=${waitSeconds}`;
  }

  private computeRetryDelayMs(err: unknown, attempt: number): number | null {
    if (err instanceof GatewayApiError) {
      if (err.isBudgetExceeded) {
        return null;
      }
      if (err.isRateLimited) {
        const seconds = err.retryAfterSeconds ?? 5;
        return Math.max(1_000, seconds * 1_000);
      }
      if (err.status >= 500) {
        return Math.min(15_000, 1_000 * 2 ** attempt);
      }
      return null;
    }
    if (err instanceof Error && err.name === "AbortError") {
      return null;
    }
    // Network / socket error: safe to retry when Idempotency-Key is set.
    return Math.min(15_000, 1_000 * 2 ** attempt);
  }

  private async requestJSON<T>(
    method: string,
    path: string,
    opts: {
      auth?: boolean;
      json?: unknown;
      body?: BodyInit;
      headers?: Record<string, string>;
      signal?: AbortSignal;
    } = {},
  ): Promise<T> {
    const res = await this.rawRequest(method, path, opts);
    if (res.status === 204) {
      return undefined as T;
    }
    return (await res.json()) as T;
  }

  private async rawRequest(
    method: string,
    path: string,
    opts: {
      auth?: boolean;
      json?: unknown;
      body?: BodyInit;
      headers?: Record<string, string>;
      signal?: AbortSignal;
    } = {},
  ): Promise<Response> {
    const headers = new Headers(this.defaultHeaders);
    if (opts.auth !== false) {
      headers.set("Authorization", `Bearer ${this.apiKey}`);
    }
    if (opts.headers) {
      for (const [k, v] of Object.entries(opts.headers)) {
        headers.set(k, v);
      }
    }

    let body: BodyInit | undefined = opts.body;
    if (opts.json !== undefined) {
      headers.set("Content-Type", "application/json");
      body = JSON.stringify(opts.json);
    }

    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body,
      signal: opts.signal,
    });

    if (!res.ok) {
      throw await parseGatewayError(res);
    }
    return res;
  }
}

async function parseGatewayError(res: Response): Promise<GatewayApiError> {
  const requestIdHeader = res.headers.get("X-Request-ID") ?? "";
  const retryAfterHeader = parseRetryAfterHeader(res.headers.get("Retry-After"));
  const text = await res.text();
  try {
    const parsed = JSON.parse(text) as Partial<ErrorEnvelope>;
    if (parsed && parsed.error && typeof parsed.error.type === "string") {
      const details = parsed.error.details;
      let retryAfter = retryAfterHeader;
      if (
        retryAfter === undefined &&
        details &&
        typeof details === "object" &&
        "retry_after_seconds" in details &&
        typeof (details as { retry_after_seconds?: unknown }).retry_after_seconds === "number"
      ) {
        retryAfter = (details as { retry_after_seconds: number }).retry_after_seconds;
      }
      return new GatewayApiError(
        res.status,
        {
          type: parsed.error.type,
          message: parsed.error.message ?? res.statusText,
          request_id: parsed.error.request_id ?? requestIdHeader,
          details: details ?? null,
        },
        retryAfter,
      );
    }
  } catch {
    // Fall through to generic error if body is non-JSON.
  }
  return new GatewayApiError(
    res.status,
    {
      type: "http_error",
      message: text || res.statusText || `HTTP ${res.status}`,
      request_id: requestIdHeader,
      details: null,
    },
    retryAfterHeader,
  );
}

function parseRetryAfterHeader(value: string | null): number | undefined {
  if (!value) {
    return undefined;
  }
  const seconds = Number(value.trim());
  if (Number.isFinite(seconds) && seconds >= 0) {
    return seconds;
  }
  return undefined;
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(signal.reason ?? new DOMException("Aborted", "AbortError"));
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal?.reason ?? new DOMException("Aborted", "AbortError"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

type NodeProcessLike = {
  env?: Record<string, string | undefined>;
  exitCode?: number;
};

function getNodeProcess(): NodeProcessLike | undefined {
  return (globalThis as { process?: NodeProcessLike }).process;
}

/**
 * Example end-to-end consumer walkthrough (synthetic data; only executed if invoked directly
 * with GW_RUN_EXAMPLE=1).
 */
export async function runExample(): Promise<void> {
  const env = getNodeProcess()?.env ?? {};
  const baseUrl = env.GW_BASE_URL ?? "http://localhost:8080";
  const apiKey =
    env.GW_APP_KEY ??
    "gwk_example_0000000000000000000000000000000000000000000000000000000000000000";
  const profile = env.GW_PROFILE ?? "code-review";

  const client = new GatewayClient({ baseUrl, apiKey });

  // 1. Check readiness & capabilities
  const ready = await client.readyz();
  const caps = await client.getProfileCapabilities(profile);
  console.log("Gateway ready:", ready.status, "Profile available:", caps.available);

  // 2. Upload an input file
  const [uploaded] = await client.uploadFiles([
    { name: "context.txt", content: "Synthetic release note context.", contentType: "text/plain" },
  ]);

  // 3. Submit an isolated read-only workspace task with source_revision & structured output
  interface ReviewOutput {
    summary: string;
    risks: string[];
  }
  const task = await client.submitAndWait<ReviewOutput>(
    {
      profile,
      input: {
        instructions: "Summarize /inputs/context.txt and inspect /source.",
        workspace: "repos/demo-service",
        workspace_mode: "isolated_readonly",
        source_revision: "0123456789abcdef0123456789abcdef01234567",
        file_ids: [uploaded.id],
      },
      output_schema: {
        type: "object",
        additionalProperties: false,
        required: ["summary", "risks"],
        properties: {
          summary: { type: "string" },
          risks: { type: "array", items: { type: "string" } },
        },
      },
    },
    { waitSeconds: 30, idempotencyKey: `example-${crypto.randomUUID()}` },
  );

  if (task.status !== "succeeded") {
    throw new GatewayTaskError(task);
  }
  console.log("Structured output:", task.result?.structured);

  // 4. Download any produced artifacts
  const artifacts = await client.listTaskArtifacts(task.id);
  for (const artifact of artifacts) {
    const bytes = await client.downloadFile(artifact.id);
    console.log("Artifact:", artifact.name, bytes.byteLength, "bytes");
  }

  // 5. Multi-turn session & follow-up turn
  const session = await client.createSession({ profile });
  const turn1 = await client.sendSessionMessage(
    session.id,
    { input: { instructions: "Remember code word: cedar." } },
    { waitSeconds: 60, idempotencyKey: `session-${session.id}-1` },
  );
  if (turn1.status !== "succeeded") {
    throw new GatewayTaskError(turn1);
  }
  const turn2 = await client.sendSessionMessage(
    session.id,
    { input: { instructions: "Repeat the code word." } },
    { waitSeconds: 60, idempotencyKey: `session-${session.id}-2` },
  );
  console.log("Session turn 2:", turn2.result?.text);
  await client.deleteSession(session.id);
}

const nodeProcess = getNodeProcess();
if (nodeProcess?.env?.GW_RUN_EXAMPLE === "1") {
  runExample().catch((err) => {
    console.error(err);
    nodeProcess.exitCode = 1;
  });
}
