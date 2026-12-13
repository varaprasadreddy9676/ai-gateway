import { lazy, Suspense, useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from '@tanstack/react-router'
import {
  AlertTriangle,
  ArrowLeft,
  Ban,
  Brain,
  CircleCheck,
  CircleHelp,
  CircleX,
  Clock,
  Coins,
  Copy,
  Download,
  Eye,
  EyeOff,
  FileText,
  HelpCircle,
  MessageSquare,
  Play,
  RotateCcw,
  Send,
  Terminal,
  Timer,
  Wrench,
} from 'lucide-react'
import { toast } from 'sonner'
import { ApiError, createApi } from '../api'
import {
  Badge,
  Button,
  Card,
  CodeBlock,
  ConfirmDialog,
  CopyText,
  EmptyState,
  ErrorCard,
  Field,
  LiveStatusPill,
  PageHeader,
  ProviderMark,
  Skeleton,
  SkeletonList,
  StatusPill,
  TextInput,
  ThinkingOrb,
  TraceView,
  type TraceSpan,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { engineLabel } from '../lib/engines'
import {
  asArray,
  asRecord,
  copyToClipboard,
  extractErrorMessage,
  extractErrorType,
  extractErrorGuidance,
  formatBytes,
  formatDuration,
  formatExactTime,
  formatRelativeTime,
  humanizeToken,
  normalizeAdminTask,
  openOrDownloadTaskFile,
} from './activity/format'
import { formatToolOutput, summarizeToolCallInput } from './activity/toolEvents'
import { getRememberedAppKey, setRememberedAppKey } from './playground/storage'
import './activity.css'

const MarkdownAnswer = lazy(() => import('./activity/MarkdownAnswer'))

type SectionId = 'section-request' | 'section-timeline' | 'section-response'

const MINI_NAV_ITEMS: { id: SectionId; label: string }[] = [
  { id: 'section-request', label: 'Request' },
  { id: 'section-timeline', label: 'Timeline' },
  { id: 'section-response', label: 'Response' },
]

function TimelineEventIcon({ type }: { type: string }) {
  if (type === 'attempt_started') return <Play size={12} aria-hidden="true" />
  if (type === 'delta' || type === 'message')
    return <MessageSquare size={12} aria-hidden="true" />
  if (type === 'tool_call') return <Wrench size={12} aria-hidden="true" />
  if (type === 'tool_result') return <Terminal size={12} aria-hidden="true" />
  if (type === 'reasoning') return <Brain size={12} aria-hidden="true" />
  if (type === 'question') return <HelpCircle size={12} aria-hidden="true" />
  if (type === 'input') return <Send size={12} aria-hidden="true" />
  if (type === 'usage') return <Coins size={12} aria-hidden="true" />
  if (type === 'requeued') return <RotateCcw size={12} aria-hidden="true" />
  if (type === 'result' || type === 'succeeded')
    return <CircleCheck size={12} aria-hidden="true" />
  if (type === 'timed_out') return <Timer size={12} aria-hidden="true" />
  if (type === 'cancelled' || type === 'canceled')
    return <Ban size={12} aria-hidden="true" />
  if (type === 'attempt_failed' || type === 'failed')
    return <CircleX size={12} aria-hidden="true" />
  return <CircleHelp size={12} aria-hidden="true" />
}

function timelineTone(
  type: string,
  data?: Record<string, unknown>,
): 'info' | 'success' | 'danger' | 'warn' | 'neutral' {
  if (type === 'attempt_started') return 'info'
  if (type === 'result' || type === 'succeeded') return 'success'
  if (type === 'attempt_failed' || type === 'failed' || type === 'timed_out')
    return 'danger'
  if (type === 'tool_result' && data?.is_error === true) return 'danger'
  if (type === 'question') return 'warn'
  if (type === 'input') return 'info'
  if (type === 'requeued') return 'warn'
  return 'neutral'
}

function buildTaskSpans(
  timeline: Record<string, unknown>[],
  accountNameMap: Map<string, string>,
  totalDurationMs?: number | null,
  inputTokens?: number,
  outputTokens?: number,
): TraceSpan[] {
  if (!timeline.length) return []
  const offsets = timeline.map((ev, i) => {
    const ms = typeof ev.offset_ms === 'number' ? Math.max(0, ev.offset_ms) : i * 250
    return ms / 1000
  })
  const totalSec = Math.max(
    offsets[offsets.length - 1] ?? 0.5,
    typeof totalDurationMs === 'number' && totalDurationMs > 0 ? totalDurationMs / 1000 : 0.5,
  )
  const spans: TraceSpan[] = []
  let currentAttempt: TraceSpan | null = null

  timeline.forEach((ev, idx) => {
    const type = typeof ev.type === 'string' ? ev.type : 'event'
    const data = asRecord(ev.data)
    const start = offsets[idx] ?? 0
    const nextStart = offsets[idx + 1] ?? totalSec
    const segDur = Math.max(0.08, nextStart - start)

    if (type === 'attempt_started') {
      if (currentAttempt) {
        currentAttempt.duration = Math.max(0.1, start - currentAttempt.start)
      }
      const attemptNum = typeof ev.attempt === 'number' && ev.attempt > 0 ? ev.attempt : spans.length + 1
      const eng = typeof data.engine === 'string' ? engineLabel(data.engine) : 'Agent'
      const mdl = typeof data.model === 'string' && data.model ? data.model : 'default'
      const accId = typeof data.account_id === 'string' ? data.account_id : ''
      const accName = (accId ? accountNameMap.get(accId) : undefined) || accId || 'Account'
      currentAttempt = {
        id: `attempt-${attemptNum}-${idx}`,
        name: `Attempt ${attemptNum} · ${eng} (${mdl})`,
        kind: 'agent',
        start,
        duration: Math.max(0.15, totalSec - start),
        input: `Account: ${accName}`,
        children: [],
      }
      spans.push(currentAttempt)
      return
    }

    const tokIn = typeof data.input_tokens === 'number' ? data.input_tokens : 0
    const tokOut = typeof data.output_tokens === 'number' ? data.output_tokens : 0
    const spanTokens = tokIn + tokOut > 0 ? tokIn + tokOut : undefined
    const toolName = typeof data.name === 'string' && data.name ? data.name : ''
    const child: TraceSpan = {
      id: `ev-${type}-${idx}`,
      name:
        type === 'delta'
          ? 'Stream response'
          : type === 'tool_call'
            ? toolName || 'Tool call'
            : type === 'tool_result'
              ? toolName
                ? `${toolName} result`
                : 'Tool result'
              : type === 'reasoning'
                ? 'Reasoning'
                : type === 'question'
                  ? 'Question asked'
                  : type === 'input'
                    ? 'Answer sent'
                    : type === 'usage'
                      ? 'Token accounting'
                      : type === 'result'
                        ? 'Complete task'
                        : humanizeToken(type),
      kind:
        type === 'delta' || type === 'message' || type === 'result' || type === 'reasoning'
          ? 'llm'
          : 'tool',
      start,
      duration: segDur,
      tokens: spanTokens,
      output:
        extractErrorMessage(data.error) ||
        (type === 'tool_call'
          ? summarizeToolCallInput(data.input) || undefined
          : type === 'tool_result'
            ? formatToolOutput(data.output).slice(0, 120) || undefined
            : typeof data.text === 'string'
              ? data.text.slice(0, 120)
              : typeof data.question === 'string'
                ? data.question.slice(0, 120)
                : undefined),
    }

    if (currentAttempt?.children) {
      currentAttempt.children.push(child)
    } else {
      spans.push(child)
    }
  })

  if (spans.length > 0 && (inputTokens !== undefined || outputTokens !== undefined)) {
    const lastSpan = spans[spans.length - 1]
    if (lastSpan && lastSpan.tokens === undefined) {
      lastSpan.tokens = (inputTokens ?? 0) + (outputTokens ?? 0)
    }
  }
  return spans
}

export function TaskDetailPage() {
  const { taskId } = useParams({ from: '/activity/tasks/$taskId' })
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const queryClient = useQueryClient()

  const [activeSection, setActiveSection] = useState<SectionId>('section-request')
  const [expandedInlineFiles, setExpandedInlineFiles] = useState<Set<number>>(
    () => new Set(),
  )
  const [replyText, setReplyText] = useState('')
  const [replyKeyInput, setReplyKeyInput] = useState('')
  const [replyError, setReplyError] = useState<unknown>(null)

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })
  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
  })

  const taskQuery = useQuery({
    queryKey: ['admin-task-details', taskId],
    queryFn: ({ signal }) => api.taskDetails(taskId, signal),
    retry: false,
    refetchInterval: (query) => {
      if (!query.state.data) return false
      const normalized = normalizeAdminTask(query.state.data)
      return normalized.status === 'queued' || normalized.status === 'running'
        ? 5000
        : false
    },
  })

  const cancelMutation = useMutation({
    mutationFn: () => api.cancelAdminTask(taskId),
    onSuccess: async () => {
      toast.success('Task cancellation requested')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['admin-task-details', taskId] }),
        queryClient.invalidateQueries({ queryKey: ['admin-tasks'] }),
        queryClient.invalidateQueries({ queryKey: ['requests'] }),
        queryClient.invalidateQueries({ queryKey: ['admin-overview'] }),
      ])
    },
    onError: (err) => {
      toast.error(err instanceof Error ? err.message : 'Failed to cancel task')
    },
  })

  const task = useMemo(
    () => (taskQuery.data ? normalizeAdminTask(taskQuery.data) : null),
    [taskQuery.data],
  )

  // Observe sections to keep sticky mini-nav highlighted while scrolling.
  useEffect(() => {
    if (!task) return
    const elements = MINI_NAV_ITEMS.map((item) =>
      document.getElementById(item.id),
    ).filter((el): el is HTMLElement => Boolean(el))
    if (elements.length === 0 || typeof IntersectionObserver === 'undefined') return

    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((entry) => entry.isIntersecting)
          .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)
        const first = visible[0]
        if (first?.target.id) {
          setActiveSection(first.target.id as SectionId)
        }
      },
      { rootMargin: '-120px 0px -55% 0px', threshold: 0.05 },
    )

    for (const el of elements) observer.observe(el)
    return () => observer.disconnect()
  }, [task])

  function scrollToSection(id: SectionId) {
    setActiveSection(id)
    const el = document.getElementById(id)
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }

  function toggleInlineFile(index: number) {
    setExpandedInlineFiles((prev) => {
      const next = new Set(prev)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }

  const apps = appsQuery.data ?? []
  const accounts = accountsQuery.data ?? []
  const appNameMap = useMemo(() => new Map(apps.map((a) => [a.id, a.name])), [apps])
  const accountNameMap = useMemo(
    () => new Map(accounts.map((a) => [a.id, a.name])),
    [accounts],
  )

  const request = asRecord(task?.request)
  const response = asRecord(task?.response)
  const reqApp = asRecord(request.application)

  const profileName =
    (typeof request.profile === 'string' && request.profile) || task?.profile || 'Task trace'

  const appId =
    (typeof reqApp.id === 'string' && reqApp.id) || task?.application_id || undefined
  const appName =
    (appId ? appNameMap.get(appId) : undefined) ||
    (typeof reqApp.name === 'string' && reqApp.name && !appNameMap.has(reqApp.name)
      ? reqApp.name
      : typeof reqApp.name === 'string'
        ? appNameMap.get(reqApp.name)
        : undefined) ||
    (task?.application && appNameMap.get(task.application)) ||
    (task?.application && task.application !== appId ? task.application : undefined) ||
    'Unassigned'

  const attempts = asArray<Record<string, unknown>>(task?.attempts)
  const latestAttempt = attempts.length > 0 ? attempts[attempts.length - 1] : undefined
  const timeline = asArray<Record<string, unknown>>(task?.timeline)
  const latestAttemptEventData = useMemo(() => {
    for (let i = timeline.length - 1; i >= 0; i -= 1) {
      const ev = timeline[i]
      if (ev?.type === 'attempt_started' || ev?.type === 'attempt_failed') {
        return asRecord(ev.data)
      }
    }
    return undefined
  }, [timeline])

  const activeEngine =
    task?.engine ||
    (typeof latestAttempt?.engine === 'string' ? latestAttempt.engine : undefined) ||
    (typeof latestAttemptEventData?.engine === 'string'
      ? latestAttemptEventData.engine
      : undefined)

  const activeAccountId =
    task?.account_id ||
    (typeof latestAttempt?.account_id === 'string' && latestAttempt.account_id) ||
    (typeof latestAttemptEventData?.account_id === 'string' &&
      latestAttemptEventData.account_id) ||
    (task?.account && accountNameMap.has(task.account) ? task.account : '') ||
    (typeof latestAttempt?.account === 'string' &&
    accountNameMap.has(latestAttempt.account)
      ? latestAttempt.account
      : '') ||
    ''

  const activeAccountName =
    (activeAccountId ? accountNameMap.get(activeAccountId) : undefined) ||
    (typeof latestAttempt?.account_name === 'string' &&
    latestAttempt.account_name &&
    !accountNameMap.has(latestAttempt.account_name)
      ? latestAttempt.account_name
      : typeof latestAttempt?.account_name === 'string'
        ? accountNameMap.get(latestAttempt.account_name)
        : undefined) ||
    (typeof latestAttemptEventData?.account_name === 'string' &&
    latestAttemptEventData.account_name &&
    !accountNameMap.has(latestAttemptEventData.account_name)
      ? latestAttemptEventData.account_name
      : typeof latestAttemptEventData?.account_name === 'string'
        ? accountNameMap.get(latestAttemptEventData.account_name)
        : undefined) ||
    (typeof latestAttempt?.account === 'string' &&
    latestAttempt.account &&
    latestAttempt.account !== activeAccountId &&
    !accountNameMap.has(latestAttempt.account)
      ? latestAttempt.account
      : undefined) ||
    (task?.account &&
    task.account !== activeAccountId &&
    !accountNameMap.has(task.account)
      ? task.account
      : undefined) ||
    activeAccountId ||
    (task?.status === 'queued' ? 'Waiting for worker' : 'Unassigned')

  const startedIso =
    task?.started_at ||
    (typeof request.submitted_at === 'string' ? request.submitted_at : undefined) ||
    task?.created_at

  const isActive = task?.status === 'queued' || task?.status === 'running'
  const isRunning = task?.status === 'running'
  const resolvedAppId =
    task?.application_id ||
    (typeof reqApp.id === 'string' ? reqApp.id : '') ||
    (typeof task?.application === 'string' && appNameMap.has(task.application)
      ? task.application
      : '')
  const rememberedAppKey = resolvedAppId ? getRememberedAppKey(resolvedAppId) : ''
  const effectiveReplyKey = replyKeyInput.trim() || rememberedAppKey

  const replyMutation = useMutation({
    mutationFn: async () => {
      const text = replyText.trim()
      if (!text || !effectiveReplyKey) return
      if (resolvedAppId && replyKeyInput.trim()) {
        setRememberedAppKey(resolvedAppId, replyKeyInput.trim())
      }
      const res = await api.sendTaskInput(effectiveReplyKey, taskId, text)
      if (!res.ok) {
        let body: unknown
        try {
          body = await res.json()
        } catch {
          body = undefined
        }
        const errBody =
          body && typeof body === 'object' && 'error' in body
            ? (body as { error?: { message?: string; type?: string; request_id?: string; details?: unknown } }).error
            : undefined
        throw new ApiError(
          errBody?.message || `${res.status} ${res.statusText}`,
          res.status,
          errBody?.type || 'request_failed',
          errBody?.request_id,
          errBody?.details,
        )
      }
    },
    onSuccess: async () => {
      setReplyText('')
      setReplyError(null)
      toast.success('Answer sent')
      await queryClient.invalidateQueries({ queryKey: ['admin-task-details', taskId] })
    },
    onError: (err) => {
      setReplyError(err)
      toast.error(err instanceof Error ? err.message : 'Failed to send input')
    },
  })

  function handleSendReply(e: FormEvent) {
    e.preventDefault()
    if (!isRunning || !replyText.trim() || !effectiveReplyKey || replyMutation.isPending) return
    setReplyError(null)
    replyMutation.mutate()
  }

  const hasQuestionEvent = timeline.some((ev) => ev.type === 'question')

  const instructions =
    typeof request.instructions === 'string' ? request.instructions : ''
  const inlineFiles = asArray<Record<string, unknown>>(request.inline_files)
  const uploadedFiles = asArray<Record<string, unknown>>(request.uploaded_files)
  const hasOutputSchema =
    request.output_schema !== undefined &&
    request.output_schema !== null &&
    request.output_schema !== 'null'

  const sessionId =
    typeof request.session_id === 'string' && request.session_id
      ? request.session_id
      : undefined
  const idempotencyKey =
    typeof request.idempotency_key === 'string' && request.idempotency_key
      ? request.idempotency_key
      : undefined
  const clientRequestId =
    typeof request.client_request_id === 'string' && request.client_request_id
      ? request.client_request_id
      : undefined

  const responseText = typeof response.text === 'string' ? response.text : ''
  const responseStructured = response.structured
  const hasStructured =
    responseStructured !== undefined && responseStructured !== null
  const responseError = response.error
  const responseErrorMsg = extractErrorMessage(responseError)
  const responseErrorType = extractErrorType(responseError)
  const artifacts = asArray<Record<string, unknown>>(
    response.artifacts ?? task?.artifacts,
  )

  const usageRec = asRecord(response.usage ?? task?.result_summary)
  const inputTokens =
    typeof usageRec.input_tokens === 'number' ? usageRec.input_tokens : undefined
  const outputTokens =
    typeof usageRec.output_tokens === 'number' ? usageRec.output_tokens : undefined

  return (
    <>
      <PageHeader
        title={task ? profileName : 'Task trace'}
        description={
          task
            ? `${appName} · Full request, execution timeline, and response trace.`
            : 'Full execution timeline, events, artifacts, and output for an agent task.'
        }
        breadcrumbs={[
          { label: 'Activity', to: '/activity' },
          { label: 'Task' },
        ]}
        action={
          <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)', flexWrap: 'wrap' }}>
            <CopyText value={taskId} display={taskId.slice(0, 14)} label="ID" />
            {task && isActive && (
              <ConfirmDialog
                title="Cancel this task?"
                description="The running operation will be asked to stop and cannot be resumed."
                trigger="Cancel"
                triggerVariant="danger"
                triggerSize="sm"
                confirmLabel="Cancel task"
                disabled={cancelMutation.isPending}
                onConfirm={async () => {
                  await cancelMutation.mutateAsync()
                }}
              />
            )}
            <Link to="/activity" search={{ tab: 'tasks' }}>
              <Button variant="secondary" size="sm" icon={<ArrowLeft size={14} />}>
                Back
              </Button>
            </Link>
          </div>
        }
      />

      {taskQuery.error && (
        <ErrorCard
          error={taskQuery.error}
          title="Could not load task trace"
          onRetry={() => void taskQuery.refetch()}
        />
      )}

      {taskQuery.isLoading ? (
        <>
          <Skeleton height={48} />
          <Card>
            <SkeletonList rows={5} rowHeight={48} />
          </Card>
        </>
      ) : !task && !taskQuery.error ? (
        <Card>
          <EmptyState
            icon={<FileText size={20} />}
            title="Task trace unavailable"
            description="No trace data was returned for this task ID."
            action={
              <Link to="/activity" search={{ tab: 'tasks' }}>
                <Button variant="secondary" size="sm">
                  Back to agent tasks
                </Button>
              </Link>
            }
          />
        </Card>
      ) : task ? (
        <>
          <div className="g-trace-meta-strip" aria-label="Task summary">
            {isActive && <ThinkingOrb state="working" size={20} aria-hidden="true" />}
            <StatusPill status={task.status} />
            <span className="g-trace-meta-sep" aria-hidden="true" />
            <span className="g-trace-meta-item">
              Profile <strong>{profileName}</strong>
            </span>
            <span className="g-trace-meta-sep" aria-hidden="true" />
            <span className="g-trace-meta-item">
              App <strong>{appName}</strong>
            </span>
            <span className="g-trace-meta-sep" aria-hidden="true" />
            <span className="g-trace-meta-item">
              {activeEngine && <ProviderMark engine={activeEngine} size="sm" />}
              <strong>{activeAccountName}</strong>
              {activeAccountId && (
                <CopyText
                  value={activeAccountId}
                  display={
                    activeAccountId.length > 14
                      ? activeAccountId.slice(0, 14)
                      : activeAccountId
                  }
                  label="account ID"
                />
              )}
            </span>
            <span className="g-trace-meta-sep" aria-hidden="true" />
            <span className="g-trace-meta-item">
              <Timer size={13} aria-hidden="true" />
              <strong className="g-mono">
                {task.status === 'running'
                  ? 'Running'
                  : formatDuration(task.duration_ms)}
              </strong>
            </span>
            <span className="g-trace-meta-sep" aria-hidden="true" />
            <span
              className="g-trace-meta-item"
              title={formatExactTime(startedIso)}
            >
              <Clock size={13} aria-hidden="true" />
              <span>Started {formatRelativeTime(startedIso)}</span>
            </span>
          </div>

          <nav className="g-sticky-nav" aria-label="Task trace sections">
            {MINI_NAV_ITEMS.map((item) => (
              <button
                key={item.id}
                type="button"
                className={`g-sticky-nav-link${activeSection === item.id ? ' is-active' : ''}`}
                onClick={() => scrollToSection(item.id)}
              >
                {item.label}
              </button>
            ))}
          </nav>

          {/* Section 1: Request */}
          <Card
            id="section-request"
            className="g-trace-section"
            title="Request"
            description="Instructions, input files, and schema submitted to the gateway."
          >
            {(sessionId || idempotencyKey || clientRequestId) && (
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-2)' }}>
                {sessionId && (
                  <CopyText value={sessionId} display={`session: ${sessionId.slice(0, 12)}`} label="session ID" />
                )}
                {idempotencyKey && (
                  <CopyText value={idempotencyKey} display={`idem: ${idempotencyKey.slice(0, 12)}`} label="idempotency key" />
                )}
                {clientRequestId && (
                  <CopyText value={clientRequestId} display={`req: ${clientRequestId.slice(0, 12)}`} label="client request ID" />
                )}
              </div>
            )}

            <div>
              <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                <span className="g-trace-subhead-label">Instructions</span>
                {instructions && (
                  <Button
                    size="sm"
                    variant="ghost"
                    icon={<Copy size={13} />}
                    onClick={() => void copyToClipboard(instructions, 'Instructions copied')}
                  >
                    Copy
                  </Button>
                )}
              </div>
              {instructions ? (
                <div className="g-trace-block">{instructions}</div>
              ) : (
                <p className="g-field-hint">No instructions were recorded.</p>
              )}
            </div>

            {(inlineFiles.length > 0 || uploadedFiles.length > 0) && (
              <div>
                <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                  <span className="g-trace-subhead-label">
                    Files ({inlineFiles.length + uploadedFiles.length})
                  </span>
                </div>
                <div className="g-trace-file-list">
                  {inlineFiles.map((file, idx) => {
                    const name =
                      typeof file.name === 'string' && file.name
                        ? file.name
                        : `Inline file ${idx + 1}`
                    const size = typeof file.size === 'number' ? file.size : undefined
                    const text = typeof file.text === 'string' ? file.text : ''
                    const truncated = Boolean(file.truncated)
                    const expanded = expandedInlineFiles.has(idx)

                    return (
                      <div key={`inline-${name}-${idx}`} className="g-trace-file-list">
                        <div className="g-trace-file-row">
                          <div className="g-trace-file-info">
                            <FileText size={15} color="var(--text-2)" aria-hidden="true" />
                            <span className="g-trace-file-name" title={name}>
                              {name}
                            </span>
                            <Badge size="sm" variant="neutral">
                              {formatBytes(size)}
                            </Badge>
                            {truncated && (
                              <Badge size="sm" variant="warn">
                                Preview truncated (64 KiB)
                              </Badge>
                            )}
                          </div>
                          <div className="g-trace-file-actions">
                            <Button
                              size="sm"
                              variant="secondary"
                              icon={expanded ? <EyeOff size={13} /> : <Eye size={13} />}
                              onClick={() => toggleInlineFile(idx)}
                            >
                              {expanded ? 'Hide' : 'View'}
                            </Button>
                            <Button
                              size="sm"
                              variant="ghost"
                              icon={<Copy size={13} />}
                              onClick={() => void copyToClipboard(text, `${name} copied`)}
                            >
                              Copy
                            </Button>
                          </div>
                        </div>
                        {expanded && (
                          <pre className="g-trace-block g-mono">{text}</pre>
                        )}
                      </div>
                    )
                  })}

                  {uploadedFiles.map((file, idx) => {
                    const id = typeof file.id === 'string' ? file.id : ''
                    const name =
                      typeof file.name === 'string' && file.name ? file.name : 'Uploaded file'
                    const size = typeof file.size === 'number' ? file.size : undefined
                    const downloadPath =
                      (typeof file.download_path === 'string' && file.download_path) ||
                      (id ? `/admin/v1/tasks/${encodeURIComponent(taskId)}/files/${encodeURIComponent(id)}` : '')

                    return (
                      <div key={`uploaded-${id || idx}`} className="g-trace-file-row">
                        <div className="g-trace-file-info">
                          <FileText size={15} color="var(--text-2)" aria-hidden="true" />
                          <span className="g-trace-file-name" title={name}>
                            {name}
                          </span>
                          <Badge size="sm" variant="neutral">
                            {formatBytes(size)}
                          </Badge>
                        </div>
                        <div className="g-trace-file-actions">
                          <Button
                            size="sm"
                            variant="secondary"
                            icon={<Eye size={13} />}
                            disabled={!downloadPath}
                            onClick={() => void openOrDownloadTaskFile(downloadPath, name, false)}
                          >
                            View
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            icon={<Download size={13} />}
                            disabled={!downloadPath}
                            onClick={() => void openOrDownloadTaskFile(downloadPath, name, true)}
                          >
                            Download
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}

            {hasOutputSchema && (
              <details className="g-trace-details">
                <summary>Output schema</summary>
                <div className="g-trace-details-body">
                  <CodeBlock
                    label="JSON Schema"
                    code={JSON.stringify(request.output_schema, null, 2)}
                  />
                </div>
              </details>
            )}
          </Card>

          {/* Section 2: Timeline */}
          <Card
            id="section-timeline"
            className="g-trace-section"
            title="Timeline"
            description="Ordered execution attempts, streamed chunks, usage, and failures."
            action={
              isActive ? (
                <LiveStatusPill
                  state={task.status === 'queued' ? 'thinking' : 'working'}
                  label={task.status === 'queued' ? 'Queued' : 'Live updates'}
                />
              ) : undefined
            }
          >
            {timeline.length === 0 ? (
              <EmptyState
                icon={<Clock size={20} />}
                title="No timeline events yet"
                description={
                  isActive
                    ? 'Waiting for the worker to emit execution events.'
                    : 'This task has no recorded execution events.'
                }
              />
            ) : (
              <>
                <TraceView
                  title={profileName}
                  spans={buildTaskSpans(
                    timeline,
                    accountNameMap,
                    task.duration_ms,
                    inputTokens,
                    outputTokens,
                  )}
                />
                <ol className="g-trace-timeline">
                {timeline.map((event, idx) => {
                  const type = typeof event.type === 'string' ? event.type : 'event'
                  const data = asRecord(event.data)
                  const tone = timelineTone(type, data)
                  const isDanger = tone === 'danger'
                  const isToolError = type === 'tool_result' && data.is_error === true
                  const toolName =
                    typeof data.name === 'string' && data.name ? data.name : ''
                  const toolSummary =
                    type === 'tool_call' ? summarizeToolCallInput(data.input) : ''
                  const toolExitCode =
                    typeof data.exit_code === 'number' ? data.exit_code : null
                  const toolOutputText =
                    type === 'tool_result' ? formatToolOutput(data.output) : ''
                  const reasoningText =
                    type === 'reasoning' && typeof data.text === 'string'
                      ? data.text
                      : ''
                  const streamedText =
                    typeof data.text === 'string'
                      ? data.text
                      : typeof data.content === 'string'
                        ? data.content
                        : typeof data.message === 'string'
                          ? data.message
                          : ''
                  const questionText =
                    type === 'question'
                      ? typeof data.text === 'string'
                        ? data.text
                        : typeof data.question === 'string'
                          ? data.question
                          : typeof data.prompt === 'string'
                            ? data.prompt
                            : streamedText
                      : ''
                  const inputAnswerText =
                    type === 'input' && typeof data.text === 'string' ? data.text : ''

                  const offsetMs =
                    typeof event.offset_ms === 'number' ? event.offset_ms : null
                  const offsetText =
                    offsetMs !== null
                      ? `${offsetMs >= 0 ? '+' : ''}${(offsetMs / 1000).toFixed(1)} s`
                      : '—'
                  const timestamp =
                    typeof event.timestamp === 'string' ? event.timestamp : undefined

                  const evAccountId =
                    typeof data.account_id === 'string' ? data.account_id : ''
                  const rawEvAccountName =
                    typeof data.account_name === 'string' && data.account_name
                      ? data.account_name
                      : typeof data.account === 'string' && data.account
                        ? data.account
                        : ''
                  const accountLabel =
                    (evAccountId ? accountNameMap.get(evAccountId) : undefined) ||
                    (rawEvAccountName
                      ? accountNameMap.get(rawEvAccountName) || rawEvAccountName
                      : '') ||
                    evAccountId
                  const effort =
                    typeof data.effort === 'string' && data.effort ? data.effort : ''
                  const isFast = data.speed === 'fast'
                  const failureCause =
                    extractErrorMessage(data.error) ||
                    extractErrorMessage(data.message) ||
                    (type === 'timed_out' ? 'Execution timed out' : 'Attempt failed')
                  const retryingRaw =
                    typeof data.retrying_on === 'string' && data.retrying_on
                      ? data.retrying_on
                      : ''
                  const retryingOn = retryingRaw
                    ? accountNameMap.get(retryingRaw) || retryingRaw
                    : ''

                  let summaryNode: ReactNode = humanizeToken(type)
                  if (type === 'attempt_started') {
                    const attemptNum =
                      typeof event.attempt === 'number' && event.attempt > 0
                        ? event.attempt
                        : 1
                    const eng =
                      typeof data.engine === 'string' ? engineLabel(data.engine) : 'Unknown engine'
                    const mdl =
                      typeof data.model === 'string' && data.model
                        ? data.model
                        : 'Model not reported'
                    summaryNode = (
                      <>
                        <span>
                          Attempt {attemptNum} started · {eng} · {mdl}
                          {accountLabel ? ` · ${accountLabel}` : ''}
                        </span>
                        {effort && (
                          <Badge size="sm" variant="neutral">
                            {effort} effort
                          </Badge>
                        )}
                        {isFast && (
                          <Badge size="sm" variant="accent">
                            Fast
                          </Badge>
                        )}
                      </>
                    )
                  } else if (type === 'delta') {
                    const count =
                      typeof data.count === 'number' && data.count > 1
                        ? ` (${data.count} chunks)`
                        : ''
                    summaryNode = `Streamed ${streamedText.length.toLocaleString()} characters${count}`
                  } else if (type === 'usage') {
                    const inTok =
                      typeof data.input_tokens === 'number' ? data.input_tokens : '—'
                    const outTok =
                      typeof data.output_tokens === 'number' ? data.output_tokens : '—'
                    const basis =
                      typeof data.cost_basis === 'string' && data.cost_basis
                        ? ` · ${data.cost_basis.replace('_', ' ')}`
                        : ''
                    summaryNode = `Usage · ${inTok} in / ${outTok} out${basis}`
                  } else if (type === 'attempt_failed') {
                    summaryNode = `Attempt failed${accountLabel ? ` on ${accountLabel}` : ''}`
                  } else if (type === 'failed') {
                    summaryNode = 'Task failed'
                  } else if (type === 'timed_out') {
                    summaryNode = 'Task timed out'
                  } else if (type === 'cancelled' || type === 'canceled') {
                    summaryNode = 'Task cancelled'
                  } else if (type === 'result') {
                    summaryNode = 'Task completed'
                  } else if (type === 'requeued') {
                    summaryNode = 'Task requeued'
                  } else if (type === 'tool_call') {
                    summaryNode = (
                      <>
                        <span>Tool call · {toolName || 'tool'}</span>
                        {toolSummary && (
                          <code className="g-mono" style={{ fontSize: 'var(--text-xs)', color: 'var(--text-2)' }}>
                            {toolSummary}
                          </code>
                        )}
                      </>
                    )
                  } else if (type === 'tool_result') {
                    summaryNode = (
                      <>
                        <span>
                          {isToolError
                            ? `Tool error${toolName ? ` · ${toolName}` : ''}`
                            : `Tool result${toolName ? ` · ${toolName}` : ''}`}
                        </span>
                        {toolExitCode !== null && (
                          <Badge size="sm" variant={isToolError ? 'danger' : 'neutral'}>
                            exit {toolExitCode}
                          </Badge>
                        )}
                      </>
                    )
                  } else if (type === 'reasoning') {
                    summaryNode = <span style={{ color: 'var(--text-3)' }}>Reasoning</span>
                  } else if (type === 'question') {
                    summaryNode = 'Agent question'
                  } else if (type === 'input') {
                    summaryNode = 'Answer sent'
                  } else if (type === 'message') {
                    summaryNode = streamedText ? 'Message emitted' : 'Message'
                  }

                  return (
                    <li key={`${type}-${idx}`} className="g-trace-timeline-item">
                      <div className="g-trace-timeline-rail" aria-hidden="true">
                        <span className={`g-trace-timeline-node is-${tone}`}>
                          <TimelineEventIcon type={type} />
                        </span>
                      </div>

                      <div
                        className={`g-trace-timeline-content${isDanger ? ' is-danger' : ''}`}
                      >
                        <div className="g-trace-timeline-head">
                          <div className="g-trace-timeline-summary">{summaryNode}</div>
                          <div className="g-trace-timeline-meta">
                            <span
                              className="g-trace-timeline-offset"
                              title={formatExactTime(timestamp)}
                            >
                              {offsetText}
                            </span>
                            {timestamp && (
                              <time
                                className="g-trace-timeline-time"
                                dateTime={timestamp}
                                title={formatExactTime(timestamp)}
                              >
                                {formatRelativeTime(timestamp)}
                              </time>
                            )}
                          </div>
                        </div>

                        {isDanger && type !== 'tool_result' && (
                          <div className="g-trace-timeline-failure-box">
                            <span>{failureCause}</span>
                            {retryingOn && (
                              <span className="g-trace-timeline-retry-note">
                                retrying on {retryingOn}
                              </span>
                            )}
                          </div>
                        )}

                        {type === 'tool_call' && data.input !== undefined && data.input !== null && (
                          <details className="g-trace-details">
                            <summary>Tool input</summary>
                            <div className="g-trace-details-body">
                              <CodeBlock
                                label="Tool input JSON"
                                code={JSON.stringify(data.input, null, 2)}
                              />
                            </div>
                          </details>
                        )}

                        {type === 'tool_result' && toolOutputText && (
                          <pre
                            className={`g-trace-block g-mono${isToolError ? ' g-trace-timeline-failure-box' : ''}`}
                            style={{ margin: 0 }}
                          >
                            {toolOutputText}
                          </pre>
                        )}

                        {type === 'reasoning' && reasoningText && (
                          <details className="g-trace-details">
                            <summary>Reasoning</summary>
                            <div className="g-trace-details-body">
                              <pre className="g-trace-block g-mono" style={{ color: 'var(--text-2)', margin: 0 }}>
                                {reasoningText}
                              </pre>
                            </div>
                          </details>
                        )}

                        {type === 'question' && questionText && (
                          <pre className="g-trace-block" style={{ margin: 0 }}>
                            {questionText}
                          </pre>
                        )}

                        {type === 'input' && inputAnswerText && (
                          <pre className="g-trace-block" style={{ margin: 0 }}>
                            {inputAnswerText}
                          </pre>
                        )}

                        {(type === 'delta' || type === 'message') && streamedText && (
                          <details className="g-trace-details">
                            <summary>
                              {type === 'delta'
                                ? 'View streamed output'
                                : 'View message text'}
                            </summary>
                            <div className="g-trace-details-body">
                              <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                                <span className="g-field-hint">
                                  {streamedText.length.toLocaleString()} characters
                                </span>
                                <Button
                                  size="sm"
                                  variant="ghost"
                                  icon={<Copy size={13} />}
                                  onClick={() =>
                                    void copyToClipboard(streamedText, 'Streamed text copied')
                                  }
                                >
                                  Copy
                                </Button>
                              </div>
                              <pre className="g-trace-block g-mono">{streamedText}</pre>
                            </div>
                          </details>
                        )}

                        {event.data !== undefined && event.data !== null && (
                          <details className="g-trace-details">
                            <summary>Raw JSON</summary>
                            <div className="g-trace-details-body">
                              <CodeBlock
                                label={`${type} payload`}
                                code={JSON.stringify(event.data, null, 2)}
                              />
                            </div>
                          </details>
                        )}
                      </div>
                    </li>
                  )
                })}
              </ol>

                {hasQuestionEvent && (
                  <form
                    className="g-form-stack"
                    onSubmit={handleSendReply}
                    aria-label="Reply to interactive task"
                    style={{
                      padding: 'var(--space-4)',
                      borderRadius: 'var(--radius-md)',
                      border: '1px solid var(--border)',
                      background: 'var(--surface-2)',
                    }}
                  >
                    <div className="g-trace-subhead">
                      <span className="g-trace-subhead-label">Interactive input</span>
                      {!isRunning && (
                        <StatusPill status={task.status} label="Task finished — input disabled" />
                      )}
                    </div>

                    {Boolean(replyError) && (
                      <ErrorCard
                        title="Could not send input"
                        error={replyError}
                      />
                    )}

                    {!rememberedAppKey && (
                      <Field
                        label="App API key"
                        htmlFor="task-reply-app-key"
                        hint="App bearer key required by POST /v1/tasks/{id}/input (remembered for this session)."
                      >
                        <TextInput
                          id="task-reply-app-key"
                          type="password"
                          allowReveal
                          autoComplete="off"
                          disabled={!isRunning}
                          value={replyKeyInput}
                          onChange={(e) => setReplyKeyInput(e.target.value)}
                          placeholder="gwk_…"
                        />
                      </Field>
                    )}

                    <div className="g-row-wrap" style={{ alignItems: 'flex-end' }}>
                      <div style={{ flex: '1 1 260px', minWidth: 0 }}>
                        <Field
                          label="Answer"
                          htmlFor="task-reply-text"
                          hint={
                            isRunning
                              ? 'Sent to the running custom CLI stdin (POST /v1/tasks/{id}/input).'
                              : 'Input is disabled because the task is no longer running.'
                          }
                        >
                          <TextInput
                            id="task-reply-text"
                            disabled={!isRunning}
                            value={replyText}
                            onChange={(e) => setReplyText(e.target.value)}
                            placeholder={isRunning ? 'Type your answer…' : 'Task finished'}
                          />
                        </Field>
                      </div>
                      <Button
                        type="submit"
                        variant="primary"
                        icon={<Send size={14} />}
                        disabled={!isRunning || !replyText.trim() || !effectiveReplyKey}
                        loading={replyMutation.isPending}
                      >
                        Send input
                      </Button>
                    </div>
                  </form>
                )}
              </>
            )}

            {attempts.length > 0 && (
              <details className="g-trace-details">
                <summary>Attempt details ({attempts.length})</summary>
                <div className="g-trace-details-body">
                  <CodeBlock
                    label="Attempts JSON"
                    code={JSON.stringify(attempts, null, 2)}
                  />
                </div>
              </details>
            )}
          </Card>

          {/* Section 3: Response */}
          <Card
            id="section-response"
            className="g-trace-section"
            title="Response"
            description="Final rendered output, structured data, generated artifacts, and token usage."
          >
            {responseErrorMsg && (
              <div className="g-error-card" role="alert">
                <div className="g-error-card-main">
                  <AlertTriangle size={18} className="g-error-card-icon" aria-hidden="true" />
                  <div>
                    <p className="g-error-card-title">
                      {responseErrorType
                        ? humanizeToken(responseErrorType)
                        : humanizeToken(task.status)}
                    </p>
                    <p className="g-error-card-msg">{responseErrorMsg}</p>
                    {extractErrorGuidance(responseError).map((line) => (
                      <p key={line} className="g-field-hint">{line}</p>
                    ))}
                    {(responseErrorType === 'workspace_permission_denied' ||
                      responseErrorMsg.includes('workspace_permission_denied')) &&
                      (typeof request.application_id === 'string' || task?.application_id) && (
                        <div style={{ marginTop: 'var(--space-2)' }}>
                          <Link
                            to="/apps/$appId"
                            params={{
                              appId: String(
                                (typeof request.application_id === 'string' && request.application_id) ||
                                  task?.application_id ||
                                  '',
                              ),
                            }}
                            search={{ tab: 'settings' }}
                            className="g-inline-link"
                          >
                            Open Workspace access settings
                          </Link>
                        </div>
                      )}
                  </div>
                </div>
              </div>
            )}

            <div>
              <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                <span className="g-trace-subhead-label">Answer</span>
                {responseText && (
                  <Button
                    size="sm"
                    variant="ghost"
                    icon={<Copy size={13} />}
                    onClick={() => void copyToClipboard(responseText, 'Answer copied')}
                  >
                    Copy
                  </Button>
                )}
              </div>

              {responseText ? (
                <div className="g-trace-block">
                  <Suspense fallback={<SkeletonList rows={3} rowHeight={24} />}>
                    <MarkdownAnswer markdown={responseText} />
                  </Suspense>
                </div>
              ) : !responseErrorMsg ? (
                <p className="g-field-hint">
                  {isActive
                    ? 'Waiting for the task to finish generating a final answer…'
                    : 'No final answer was recorded.'}
                </p>
              ) : null}
            </div>

            {hasStructured && (
              <div>
                <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                  <span className="g-trace-subhead-label">Structured output</span>
                </div>
                <CodeBlock
                  label="Structured JSON"
                  code={JSON.stringify(responseStructured, null, 2)}
                />
              </div>
            )}

            {artifacts.length > 0 && (
              <div>
                <div className="g-trace-subhead" style={{ marginBottom: 'var(--space-2)' }}>
                  <span className="g-trace-subhead-label">
                    Artifacts ({artifacts.length})
                  </span>
                </div>
                <div className="g-trace-file-list">
                  {artifacts.map((artifact, idx) => {
                    const id = typeof artifact.id === 'string' ? artifact.id : ''
                    const name =
                      typeof artifact.name === 'string' && artifact.name
                        ? artifact.name
                        : `Artifact ${idx + 1}`
                    const size =
                      typeof artifact.size === 'number' ? artifact.size : undefined
                    const contentType =
                      typeof artifact.content_type === 'string' && artifact.content_type
                        ? artifact.content_type
                        : ''
                    const downloadPath =
                      (typeof artifact.download_path === 'string' &&
                        artifact.download_path) ||
                      (id
                        ? `/admin/v1/tasks/${encodeURIComponent(taskId)}/files/${encodeURIComponent(id)}`
                        : '')

                    return (
                      <div key={`artifact-${id || name}-${idx}`} className="g-trace-file-row">
                        <div className="g-trace-file-info">
                          <FileText size={15} color="var(--text-2)" aria-hidden="true" />
                          <span className="g-trace-file-name" title={name}>
                            {name}
                          </span>
                          <Badge size="sm" variant="neutral">
                            {formatBytes(size)}
                          </Badge>
                          {contentType && (
                            <span className="g-field-hint">{contentType}</span>
                          )}
                        </div>
                        <div className="g-trace-file-actions">
                          <Button
                            size="sm"
                            variant="secondary"
                            icon={<Download size={13} />}
                            disabled={!downloadPath}
                            title={
                              downloadPath
                                ? `Download ${name}`
                                : 'Download unavailable (metadata only)'
                            }
                            onClick={() =>
                              void openOrDownloadTaskFile(downloadPath, name, true)
                            }
                          >
                            Download
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}

            {(inputTokens !== undefined || outputTokens !== undefined) && (
              <div className="g-token-strip" aria-label="Token usage">
                <span>
                  Input tokens: <strong>{(inputTokens ?? 0).toLocaleString()}</strong>
                </span>
                <span>
                  Output tokens: <strong>{(outputTokens ?? 0).toLocaleString()}</strong>
                </span>
                <span>
                  Total:{' '}
                  <strong>
                    {((inputTokens ?? 0) + (outputTokens ?? 0)).toLocaleString()}
                  </strong>
                </span>
              </div>
            )}
          </Card>
        </>
      ) : null}
    </>
  )
}
