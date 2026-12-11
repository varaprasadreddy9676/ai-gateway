import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowDown, Info, Pause, Play, RefreshCw, ScrollText } from 'lucide-react'
import type { LogEntry } from '../../api'
import {
  Badge,
  Button,
  Card,
  CodeBlock,
  EmptyState,
  ErrorCard,
  Select,
  SkeletonList,
  StatusPill,
  TextInput,
} from '../../components'
import { formatDateTime, useApi } from './shared'

const POLL_MS = 2500
const MAX_CLIENT_LOGS = 1000

const SERVICE_OPTIONS = [
  { value: 'all', label: 'All services' },
  { value: 'gateway', label: 'gateway' },
  { value: 'worker', label: 'worker' },
]

const LEVEL_OPTIONS = [
  { value: 'all', label: 'All levels' },
  { value: 'debug', label: 'debug' },
  { value: 'info', label: 'info' },
  { value: 'warn', label: 'warn' },
  { value: 'error', label: 'error' },
]

const LIMIT_OPTIONS = [
  { value: '100', label: '100 rows' },
  { value: '200', label: '200 rows' },
  { value: '500', label: '500 rows' },
]

function levelToStatus(level: string): 'danger' | 'warn' | 'info' | 'unknown' {
  const lower = level.toLowerCase()
  if (lower === 'error' || lower === 'fatal') return 'danger'
  if (lower === 'warn' || lower === 'warning') return 'warn'
  if (lower === 'info') return 'info'
  return 'unknown'
}

function formatLogTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString([], {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

export function LogsPanel() {
  const api = useApi()
  const [service, setService] = useState('all')
  const [level, setLevel] = useState('all')
  const [limit, setLimit] = useState('200')
  const [taskIdFilter, setTaskIdFilter] = useState('')
  const [requestIdFilter, setRequestIdFilter] = useState(() => {
    if (typeof window === 'undefined') return ''
    const saved = window.sessionStorage.getItem('gw.logs.requestFilter') || ''
    if (saved) window.sessionStorage.removeItem('gw.logs.requestFilter')
    return saved
  })

  const [entries, setEntries] = useState<LogEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>(null)
  const [liveEnabled, setLiveEnabled] = useState(true)
  const [streamMode, setStreamMode] = useState<'stream' | 'polling'>('stream')
  const [scrolledAway, setScrolledAway] = useState(false)
  const [tabHidden, setTabHidden] = useState(
    () => typeof document !== 'undefined' && document.visibilityState === 'hidden',
  )

  const highestIdRef = useRef(0)
  const listRef = useRef<HTMLDivElement>(null)
  const shouldStickRef = useRef(true)

  const buildQuery = useCallback(
    (afterId?: number) => {
      const qs = new URLSearchParams({ limit })
      if (service !== 'all') qs.set('service', service)
      if (level !== 'all') qs.set('level', level)
      if (taskIdFilter.trim()) qs.set('task_id', taskIdFilter.trim())
      if (requestIdFilter.trim()) qs.set('request_id', requestIdFilter.trim())
      if (afterId && afterId > 0) qs.set('after', String(afterId))
      return `?${qs.toString()}`
    },
    [service, level, limit, taskIdFilter, requestIdFilter],
  )

  const buildStreamQuery = useCallback(
    (afterId?: number) => {
      const qs = new URLSearchParams()
      if (service !== 'all') qs.set('service', service)
      if (level !== 'all') qs.set('level', level)
      if (taskIdFilter.trim()) qs.set('task_id', taskIdFilter.trim())
      if (requestIdFilter.trim()) qs.set('request_id', requestIdFilter.trim())
      if (afterId && afterId > 0) qs.set('after', String(afterId))
      const raw = qs.toString()
      return raw ? `?${raw}` : ''
    },
    [service, level, taskIdFilter, requestIdFilter],
  )

  const appendEntries = useCallback((incoming: LogEntry[]) => {
    if (incoming.length === 0) return
    setEntries((prev) => {
      const seen = new Set(prev.map((item) => item.id))
      const fresh = incoming.filter((item) => !seen.has(item.id))
      if (fresh.length === 0) return prev
      const merged = [...prev, ...fresh].slice(-MAX_CLIENT_LOGS)
      highestIdRef.current = merged.reduce(
        (max, row) => Math.max(max, row.id),
        highestIdRef.current,
      )
      return merged
    })
  }, [])

  const fetchInitial = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const res = await api.logs(buildQuery())
      // Backend returns DESC for initial page; reverse to chronological oldest->newest so new polls append cleanly.
      const chronological = [...(res.logs ?? [])].reverse().slice(-MAX_CLIENT_LOGS)
      highestIdRef.current = chronological.reduce((max, row) => Math.max(max, row.id), 0)
      setEntries(chronological)
      setScrolledAway(false)
      shouldStickRef.current = true
    } catch (err) {
      setError(err)
    } finally {
      setLoading(false)
    }
  }, [api, buildQuery])

  useEffect(() => {
    void fetchInitial()
  }, [fetchInitial])

  useEffect(() => {
    if (typeof document === 'undefined') return
    const onVisibility = () => {
      setTabHidden(document.visibilityState === 'hidden')
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])

  // Auto-scroll to bottom when sticking to live tail
  useEffect(() => {
    if (!shouldStickRef.current || !listRef.current) return
    listRef.current.scrollTop = listRef.current.scrollHeight
  }, [entries.length])

  const pollingPaused = !liveEnabled || scrolledAway || tabHidden

  useEffect(() => {
    if (loading || error || pollingPaused) return
    const controller = new AbortController()
    let fallbackTimer: number | undefined

    const startPolling = () => {
      setStreamMode('polling')
      if (fallbackTimer !== undefined) window.clearInterval(fallbackTimer)
      fallbackTimer = window.setInterval(() => {
        void api
          .logs(buildQuery(highestIdRef.current), controller.signal)
          .then((res) => appendEntries(res.logs ?? []))
          .catch(() => {
            // Ignore transient poll errors; manual refresh / retry remains available
          })
      }, POLL_MS)
    }

    const startStream = async () => {
      try {
        const res = await api.logsStream(
          buildStreamQuery(highestIdRef.current),
          highestIdRef.current,
          controller.signal,
        )
        const contentType = res.headers.get('content-type') || ''
        if (!res.ok || !res.body || !contentType.includes('text/event-stream')) {
          startPolling()
          return
        }
        setStreamMode('stream')

        const reader = res.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''

        while (!controller.signal.aborted) {
          const part = await reader.read()
          if (part.done) break
          buffer += decoder.decode(part.value, { stream: true })
          const chunks = buffer.split(/\r?\n\r?\n/)
          buffer = chunks.pop() ?? ''

          const batch: LogEntry[] = []
          for (const chunk of chunks) {
            if (!chunk.trim()) continue
            const lines = chunk.split(/\r?\n/)
            if (lines.every((l) => l.startsWith(':'))) continue
            const evType =
              lines
                .find((l) => l.startsWith('event:'))
                ?.slice(6)
                .trim() || 'message'
            const idLine = lines.find((l) => l.startsWith('id:'))?.slice(3).trim()
            const parsedId = idLine ? Number(idLine) : NaN
            if (Number.isFinite(parsedId) && parsedId > highestIdRef.current) {
              highestIdRef.current = parsedId
            }
            if (evType !== 'log') continue
            const dataText = lines
              .filter((l) => l.startsWith('data:'))
              .map((l) => l.slice(5).trimStart())
              .join('\n')
            if (!dataText) continue
            try {
              batch.push(JSON.parse(dataText) as LogEntry)
            } catch {
              // ignore malformed log chunk
            }
          }
          if (batch.length > 0) appendEntries(batch)
        }

        if (!controller.signal.aborted) {
          startPolling()
        }
      } catch {
        if (!controller.signal.aborted) {
          startPolling()
        }
      }
    }

    void startStream()

    return () => {
      if (fallbackTimer !== undefined) window.clearInterval(fallbackTimer)
      controller.abort()
    }
  }, [api, appendEntries, buildQuery, buildStreamQuery, error, loading, pollingPaused])

  function handleScroll() {
    const el = listRef.current
    if (!el) return
    const nearBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 28
    shouldStickRef.current = nearBottom
    setScrolledAway(!nearBottom)
  }

  function jumpToLatest() {
    shouldStickRef.current = true
    setScrolledAway(false)
    if (listRef.current) {
      listRef.current.scrollTop = listRef.current.scrollHeight
    }
  }

  return (
    <div className="g-stack">
      <div className="g-notice-inline is-info">
        <span className="g-notice-lead">
          <Info size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
          <span>
            Only warnings and errors are persisted by default (<code>GW_LOG_STREAM_LEVEL</code>).
          </span>
        </span>
      </div>

      <Card
        title="Console logs"
        description="Streaming structured log entries from gateway and worker processes."
        action={
          <div className="g-row-wrap">
            <Button
              size="sm"
              variant={pollingPaused ? 'secondary' : 'ghost'}
              icon={pollingPaused ? <Play size={13} /> : <Pause size={13} />}
              onClick={() => {
                if (scrolledAway) {
                  jumpToLatest()
                  setLiveEnabled(true)
                } else {
                  setLiveEnabled((prev) => !prev)
                }
              }}
            >
              {scrolledAway
                ? 'Resume tail'
                : !liveEnabled
                  ? 'Resume live'
                  : tabHidden
                    ? 'Paused (hidden)'
                    : streamMode === 'stream'
                      ? 'Live stream'
                      : 'Live polling'}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              icon={<RefreshCw size={13} className={loading ? 'g-spin' : undefined} />}
              onClick={() => void fetchInitial()}
            >
              Refresh
            </Button>
          </div>
        }
      >
        <div className="g-stack">
          <div className="g-activity-filters">
            <Select
              label="Service filter"
              className="g-filter-chip"
              value={service}
              onChange={setService}
              options={SERVICE_OPTIONS}
            />
            <Select
              label="Level filter"
              className="g-filter-chip"
              value={level}
              onChange={setLevel}
              options={LEVEL_OPTIONS}
            />
            <Select
              label="Limit"
              className="g-filter-chip"
              value={limit}
              onChange={setLimit}
              options={LIMIT_OPTIONS}
            />
            <TextInput
              aria-label="Filter by task ID"
              placeholder="task_id"
              value={taskIdFilter}
              onChange={(e) => setTaskIdFilter(e.target.value)}
              style={{ maxWidth: 160 }}
            />
            <TextInput
              aria-label="Filter by request ID"
              placeholder="request_id"
              value={requestIdFilter}
              onChange={(e) => setRequestIdFilter(e.target.value)}
              style={{ maxWidth: 180 }}
            />
            {scrolledAway && (
              <Button size="sm" variant="secondary" icon={<ArrowDown size={13} />} onClick={jumpToLatest}>
                Jump to latest
              </Button>
            )}
          </div>

          {error ? (
            <ErrorCard
              title="Could not load logs"
              error={error}
              onRetry={() => void fetchInitial()}
            />
          ) : loading ? (
            <SkeletonList rows={6} rowHeight={36} />
          ) : entries.length === 0 ? (
            <EmptyState
              icon={<ScrollText size={20} />}
              title="No logs at this level"
              description="No persisted log events match the selected service and level filters."
            />
          ) : (
            <div
              ref={listRef}
              onScroll={handleScroll}
              role="log"
              aria-label="Gateway and worker logs"
              style={{
                maxHeight: 520,
                overflowY: 'auto',
                borderRadius: 'var(--radius-sm)',
                border: '1px solid var(--border)',
                background: 'var(--surface-2)',
              }}
            >
              {entries.map((entry) => {
                const hasAttrs =
                  entry.attrs !== undefined &&
                  entry.attrs !== null &&
                  (typeof entry.attrs !== 'object' || Object.keys(entry.attrs as object).length > 0)
                return (
                  <div
                    key={entry.id}
                    style={{
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 6,
                      padding: 'var(--space-2) var(--space-3)',
                      borderBottom: '1px solid var(--border-subtle)',
                      fontSize: 'var(--text-xs)',
                    }}
                  >
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        gap: 'var(--space-2)',
                        flexWrap: 'wrap',
                      }}
                    >
                      <span
                        className="g-mono"
                        style={{ color: 'var(--text-3)', flexShrink: 0 }}
                        title={formatDateTime(entry.at)}
                      >
                        {formatLogTime(entry.at)}
                      </span>
                      <StatusPill status={levelToStatus(entry.level)} label={entry.level} />
                      <Badge size="sm" variant="neutral">
                        {entry.service}
                      </Badge>
                      <span style={{ color: 'var(--text)', overflowWrap: 'anywhere', flex: 1 }}>
                        {entry.message}
                      </span>
                    </div>

                    {hasAttrs && (
                      <details className="g-trace-details">
                        <summary>Attributes</summary>
                        <div className="g-trace-details-body">
                          <CodeBlock
                            label="Log attrs JSON"
                            code={JSON.stringify(entry.attrs, null, 2)}
                          />
                        </div>
                      </details>
                    )}
                  </div>
                )
              })}
            </div>
          )}

          {entries.length > 0 && (
            <span className="g-field-hint">
              Showing {entries.length.toLocaleString()} {entries.length === 1 ? 'entry' : 'entries'}
              {pollingPaused
                ? ' · Live updates paused'
                : streamMode === 'stream'
                  ? ' · Streaming via SSE'
                  : ' · Polling every 2.5s'}
            </span>
          )}
        </div>
      </Card>
    </div>
  )
}
