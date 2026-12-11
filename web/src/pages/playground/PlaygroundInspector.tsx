import { Link } from '@tanstack/react-router'
import {
  Activity,
  AlertTriangle,
  Ban,
  Brain,
  CheckCircle2,
  Coins,
  ExternalLink,
  HelpCircle,
  MessageSquare,
  Play,
  RotateCcw,
  Send,
  Terminal,
  Timer,
  Wrench,
  XCircle,
} from 'lucide-react'
import type { Account } from '../../api'
import {
  Badge,
  Button,
  Card,
  CopyText,
  EmptyState,
  ProviderMark,
  StatusPill,
  Thinking,
  type ThinkingStep,
} from '../../components'
import { engineLabel } from '../../lib/engines'
import { compactNumber, duration } from '../../lib/format'
import { summarizeToolCallInput } from '../activity/toolEvents'

export interface PlaygroundEvent {
  id: string
  type: string
  data: string
  timestamp?: number
}

export interface PlaygroundInspectorProps {
  mode: 'chat' | 'task'
  appName: string
  profile: string
  taskId: string
  requestId: string
  status: string | null
  busy: boolean
  elapsedMs: number | null
  events: PlaygroundEvent[]
  accounts: Account[]
  resultUsage?: { inputTokens?: number; outputTokens?: number }
}

function tryParseJson(raw: string): Record<string, unknown> | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as unknown
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null
  } catch {
    return null
  }
}

function EventIcon({ type }: { type: string }) {
  switch (type) {
    case 'attempt_started':
    case 'submitted':
      return <Play size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'delta':
    case 'message':
      return <MessageSquare size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'tool_call':
      return <Wrench size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'tool_result':
      return <Terminal size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'reasoning':
      return <Brain size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'question':
      return (
        <HelpCircle
          size={13}
          className="g-play-timeline-icon"
          style={{ color: 'var(--warn)' }}
          aria-hidden="true"
        />
      )
    case 'input':
      return <Send size={13} className="g-play-timeline-icon" style={{ color: 'var(--accent)' }} aria-hidden="true" />
    case 'usage':
      return <Coins size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'requeued':
      return <RotateCcw size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'result':
    case 'completed':
      return <CheckCircle2 size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'timed_out':
      return <Timer size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'cancelled':
    case 'canceled':
      return <Ban size={13} className="g-play-timeline-icon" aria-hidden="true" />
    case 'attempt_failed':
    case 'failed':
    case 'stream_error':
      return <XCircle size={13} className="g-play-timeline-icon" style={{ color: 'var(--danger)' }} aria-hidden="true" />
    default:
      return <Activity size={13} className="g-play-timeline-icon" aria-hidden="true" />
  }
}

interface DisplayEvent {
  key: string
  type: string
  line: string
  raw?: string
}

function buildDisplayTimeline(
  events: PlaygroundEvent[],
  accountNameById: Map<string, string>,
): DisplayEvent[] {
  const out: DisplayEvent[] = []
  let streamingChars = 0

  const flushStreaming = (suffixKey: string) => {
    if (streamingChars > 0) {
      out.push({
        key: `stream-${suffixKey}`,
        type: 'delta',
        line: `Streamed ${streamingChars.toLocaleString()} characters`,
      })
      streamingChars = 0
    }
  }

  events.forEach((ev, idx) => {
    const d = tryParseJson(ev.data)
    if (ev.type === 'delta') {
      const text = typeof d?.text === 'string' ? d.text : ev.data
      streamingChars += text.length
      return
    }

    flushStreaming(String(idx))

    let line = ev.type.replaceAll('_', ' ').replace(/\b\w/g, (c) => c.toUpperCase())
    if (ev.type === 'submitted') {
      line = 'Task submitted'
    } else if (ev.type === 'queued') {
      line = 'Queued for worker'
    } else if (ev.type === 'attempt_started' && d) {
      const attemptNum = typeof d.attempt === 'number' ? ` ${d.attempt}` : ''
      const eng = typeof d.engine === 'string' ? engineLabel(d.engine) : 'Unknown engine'
      const model = typeof d.model === 'string' && d.model ? d.model : 'Unknown model'
      const effort = typeof d.effort === 'string' && d.effort ? `${d.effort} effort` : ''
      const speed = d.speed === 'fast' ? 'Fast' : ''
      const accId = typeof d.account_id === 'string' ? d.account_id : ''
      const acc =
        (typeof d.account_name === 'string' && d.account_name) ||
        (typeof d.account === 'string' && d.account) ||
        (accId ? accountNameById.get(accId) || accId : '') ||
        'Unknown account'

      line = [
        `Attempt${attemptNum} started`,
        eng,
        model,
        effort,
        speed,
        acc,
      ]
        .filter(Boolean)
        .join(' · ')
    } else if (ev.type === 'tool_call' && d) {
      const name = typeof d.name === 'string' && d.name ? d.name : 'tool'
      const summary = summarizeToolCallInput(d.input)
      line = summary ? `Tool call · ${name} (${summary})` : `Tool call · ${name}`
    } else if (ev.type === 'tool_result' && d) {
      const name = typeof d.name === 'string' && d.name ? d.name : 'tool'
      line = d.is_error === true ? `Tool error · ${name}` : `Tool result · ${name}`
    } else if (ev.type === 'reasoning') {
      line = 'Reasoning step'
    } else if (ev.type === 'question') {
      const qText =
        (d &&
          ((typeof d.text === 'string' && d.text) ||
            (typeof d.question === 'string' && d.question) ||
            (typeof d.prompt === 'string' && d.prompt) ||
            (typeof d.message === 'string' && d.message))) ||
        (ev.data && !ev.data.startsWith('{') ? ev.data : '')
      line = qText ? `Question · ${qText}` : 'Question'
    } else if (ev.type === 'input') {
      const inputText =
        (d && typeof d.text === 'string' && d.text) ||
        (ev.data && !ev.data.startsWith('{') ? ev.data : '')
      line = inputText ? `Input sent · ${inputText}` : 'Input sent'
    } else if (ev.type === 'usage' && d) {
      const inTok = d.input_tokens ?? d.prompt_tokens
      const outTok = d.output_tokens ?? d.completion_tokens
      line = `Usage · ${typeof inTok === 'number' ? compactNumber(inTok) : '—'} in / ${typeof outTok === 'number' ? compactNumber(outTok) : '—'} out`
    } else if (ev.type === 'attempt_failed' && d) {
      const errText =
        typeof d.error === 'string'
          ? d.error
          : typeof d.message === 'string'
            ? d.message
            : 'Attempt failed'
      line = `Attempt failed · ${errText}`
    } else if (ev.type === 'requeued') {
      line = 'Requeued for fallback target'
    } else if (ev.type === 'completed' || ev.type === 'result') {
      line = 'Completed'
    } else if (ev.type === 'stream_error') {
      line = `Stream error · ${ev.data || 'Connection interrupted'}`
    } else if (ev.type === 'failed' && d) {
      const msg = typeof d.message === 'string' ? d.message : 'Task failed'
      line = `Failed · ${msg}`
    }

    out.push({
      key: ev.id || `${ev.type}-${idx}`,
      type: ev.type,
      line,
      raw: ev.data && ev.type !== 'completed' ? ev.data : undefined,
    })
  })

  flushStreaming('end')
  return out
}

export function PlaygroundInspector({
  mode,
  appName,
  profile,
  taskId,
  requestId,
  status,
  busy,
  elapsedMs,
  events,
  accounts,
  resultUsage,
}: PlaygroundInspectorProps) {
  const accountNameById = new Map(accounts.map((a) => [a.id, a.name]))

  const meta = events.reduce(
    (acc, ev) => {
      const d = tryParseJson(ev.data)
      if (!d) return acc
      if (ev.type === 'attempt_started') {
        return {
          ...acc,
          engine: typeof d.engine === 'string' ? d.engine : acc.engine,
          model: typeof d.model === 'string' ? d.model : acc.model,
          accountId: typeof d.account_id === 'string' ? d.account_id : acc.accountId,
          accountName:
            (typeof d.account_name === 'string' && d.account_name) ||
            (typeof d.account === 'string' && d.account) ||
            acc.accountName,
        }
      }
      if (ev.type === 'usage') {
        const inTok = d.input_tokens ?? d.prompt_tokens
        const outTok = d.output_tokens ?? d.completion_tokens
        return {
          ...acc,
          inputTokens: typeof inTok === 'number' ? inTok : acc.inputTokens,
          outputTokens: typeof outTok === 'number' ? outTok : acc.outputTokens,
        }
      }
      if (ev.type === 'completed' && typeof d.model === 'string' && !acc.model) {
        return { ...acc, model: d.model }
      }
      return acc
    },
    {
      engine: '',
      model: '',
      accountId: '',
      accountName: '',
      inputTokens: undefined as number | undefined,
      outputTokens: undefined as number | undefined,
    },
  )

  const resolvedAccountName =
    meta.accountName ||
    (meta.accountId ? accountNameById.get(meta.accountId) || meta.accountId : '')
  const inputTokens = meta.inputTokens ?? resultUsage?.inputTokens
  const outputTokens = meta.outputTokens ?? resultUsage?.outputTokens
  const displayTimeline = buildDisplayTimeline(events, accountNameById)
  const thinkingSteps: ThinkingStep[] = displayTimeline.map((item, idx) => {
    const isLast = idx === displayTimeline.length - 1
    const isFail =
      item.type === 'attempt_failed' || item.type === 'failed' || item.type === 'stream_error'
    const isRetry = item.type === 'requeued' || isFail
    const state: ThinkingStep['state'] = isRetry ? 'retry' : busy && isLast ? 'running' : 'done'
    return { label: item.line, state }
  })
  const hasRunData = Boolean(status || taskId || requestId || events.length > 0 || busy)

  return (
    <aside className="g-play-inspector" aria-label="Run details">
      <Card
        title="Run details"
        description={
          mode === 'task'
            ? 'Live agent execution events and routing metadata.'
            : 'Chat completion timing, usage, and available routing info.'
        }
        action={
          status ? (
            <StatusPill status={status} />
          ) : busy ? (
            <StatusPill status="running" label="Running" />
          ) : (
            <Badge size="sm">Idle</Badge>
          )
        }
      >
        {!hasRunData ? (
          <EmptyState
            icon={<Activity size={18} />}
            title="No run yet"
            description="Send a message or task to inspect live routing events, tokens, and timing."
          />
        ) : (
          <div className="g-form-stack">
            <dl className="g-dl">
              <dt>App</dt>
              <dd>{appName || '—'}</dd>

              <dt>Profile</dt>
              <dd>{profile || '—'}</dd>

              <dt>Mode</dt>
              <dd>{mode === 'task' ? 'Agent task' : 'Chat'}</dd>

              <dt>Engine</dt>
              <dd>
                {meta.engine ? (
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                    <ProviderMark engine={meta.engine} size="sm" />
                    <span>{engineLabel(meta.engine)}</span>
                  </span>
                ) : (
                  <span className="g-field-hint">
                    {mode === 'chat' ? 'Not exposed in chat stream' : 'Waiting…'}
                  </span>
                )}
              </dd>

              <dt>Model</dt>
              <dd>
                {meta.model ? (
                  <code className="g-mono" style={{ fontSize: 'var(--text-xs)' }}>
                    {meta.model}
                  </code>
                ) : (
                  <span className="g-field-hint">
                    {mode === 'chat' ? 'Routed by profile' : 'Waiting…'}
                  </span>
                )}
              </dd>

              <dt>Account</dt>
              <dd>
                {resolvedAccountName || (
                  <span className="g-field-hint">
                    {mode === 'chat' ? 'Not exposed in chat stream' : 'Waiting…'}
                  </span>
                )}
              </dd>

              <dt>Tokens</dt>
              <dd className="g-mono">
                {inputTokens !== undefined || outputTokens !== undefined
                  ? `${inputTokens !== undefined ? inputTokens.toLocaleString() : '—'} in / ${outputTokens !== undefined ? outputTokens.toLocaleString() : '—'} out`
                  : '—'}
              </dd>

              <dt>Duration</dt>
              <dd className="g-mono">
                {elapsedMs !== null ? duration(elapsedMs) : busy ? 'Running…' : '—'}
              </dd>

              {taskId && (
                <>
                  <dt>Task ID</dt>
                  <dd>
                    <CopyText value={taskId} display={taskId.slice(0, 14)} label="task ID" />
                  </dd>
                </>
              )}

              {!taskId && requestId && (
                <>
                  <dt>Request ID</dt>
                  <dd>
                    <CopyText value={requestId} display={requestId.slice(0, 14)} label="request ID" />
                  </dd>
                </>
              )}
            </dl>

            {mode === 'chat' && !meta.engine && (
              <div className="g-notice-inline">
                <span className="g-notice-lead">
                  <AlertTriangle size={14} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
                  <span>
                    Chat completions stream OpenAI-format chunks without internal routing metadata.
                    Check <Link to="/activity" className="g-inline-link">Activity</Link> for
                    engine and account logs.
                  </span>
                </span>
              </div>
            )}

            <div className="g-form-stack" style={{ gap: 'var(--space-2)' }}>
              <span className="g-field-label">Event timeline</span>
              {displayTimeline.length === 0 ? (
                <span className="g-field-hint">Waiting for events…</span>
              ) : (
                <>
                  {mode === 'task' && (
                    <Thinking
                      title={busy ? 'Running task' : 'Task trace'}
                      summary={`${thinkingSteps.length} ${thinkingSteps.length === 1 ? 'event' : 'events'}`}
                      running={busy}
                      collapseWhenDone={false}
                      defaultOpen
                      steps={thinkingSteps}
                    />
                  )}
                  <ol className="g-play-timeline" role="log" aria-live="polite">
                    {displayTimeline.map((item) => (
                      <li key={item.key} className="g-play-timeline-item">
                        <div className="g-play-timeline-line">
                          <EventIcon type={item.type} />
                          <span>{item.line}</span>
                        </div>
                        {item.raw && (
                          <details className="g-play-timeline-raw">
                            <summary>Raw payload</summary>
                            <pre>{item.raw}</pre>
                          </details>
                        )}
                      </li>
                    ))}
                  </ol>
                </>
              )}
            </div>

            {taskId && (
              <Link to="/activity/tasks/$taskId" params={{ taskId }}>
                <Button
                  variant="secondary"
                  size="sm"
                  fullWidth
                  iconRight={<ExternalLink size={13} />}
                >
                  Open full trace
                </Button>
              </Link>
            )}
          </div>
        )}
      </Card>
    </aside>
  )
}
