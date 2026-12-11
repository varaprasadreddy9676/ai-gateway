import { lazy, Suspense, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { Link, useSearch } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { useReducedMotion } from 'motion/react'
import {
  Bot,
  Check,
  Copy,
  FileText,
  HelpCircle,
  Image as ImageIcon,
  KeyRound,
  LoaderCircle,
  MessageSquare,
  PanelRight,
  Paperclip,
  RotateCcw,
  Send,
  Square,
  User,
  X,
} from 'lucide-react'
import { toast } from 'sonner'
import { ApiError, createApi } from '../api'
import {
  Badge,
  BorderBeam,
  Button,
  Card,
  EmptyState,
  ErrorCard,
  Field,
  IconButton,
  Kbd,
  PageHeader,
  SegmentedControl,
  Select,
  Skeleton,
  StatusPill,
  TextInput,
  ThinkingOrb,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { profileSupportsCapability } from '../lib/capabilities'
import { useEngineRegistry } from '../lib/engines'
import { useTheme } from '../lib/useTheme'
import { PlaygroundInspector, type PlaygroundEvent } from './playground/PlaygroundInspector'
import { MediaPanel } from './playground/MediaPanel'
import {
  clearPreselectedPlaygroundApp,
  clearRememberedAppKey,
  getRememberedAppKey,
  peekPreselectedPlaygroundApp,
  setRememberedAppKey,
} from './playground/storage'
import './apps-profiles-playground.css'

const MarkdownView = lazy(() => import('../components/MarkdownView'))

type PlayMode = 'chat' | 'task' | 'media'

interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  incomplete?: boolean
  artifacts?: { name: string; size: number }[]
  taskId?: string
}

interface AttachedFileItem {
  localId: string
  file: File
  name: string
  size: number
  status: 'uploading' | 'uploaded' | 'pending' | 'error'
  uploadedId?: string
  error?: string
}

async function parseErrorResponse(res: Response): Promise<ApiError> {
  let body: unknown
  try {
    body = await res.json()
  } catch {
    body = undefined
  }
  const errObj =
    body && typeof body === 'object' && 'error' in body
      ? (body as { error?: { message?: string; type?: string; request_id?: string; details?: unknown } })
          .error
      : undefined
  return new ApiError(
    errObj?.message || `${res.status} ${res.statusText}`,
    res.status,
    errObj?.type || 'request_failed',
    errObj?.request_id || res.headers.get('X-Request-ID') || undefined,
    errObj?.details,
  )
}

async function uploadFilesToGateway(
  appKey: string,
  files: File[],
  signal?: AbortSignal,
): Promise<{ id: string; name: string; size: number }[]> {
  const form = new FormData()
  for (const f of files) {
    form.append('file', f, f.name)
  }
  const res = await fetch('/v1/files', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${appKey}`,
    },
    body: form,
    signal,
  })
  if (!res.ok) throw await parseErrorResponse(res)
  return (await res.json()) as { id: string; name: string; size: number }[]
}

let msgCounter = 0
function nextId(prefix: string): string {
  msgCounter += 1
  return `${prefix}-${Date.now()}-${msgCounter}`
}

export function PlaygroundPage() {
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const search = useSearch({ from: '/playground' })
  const { resolvedTheme } = useTheme()
  const reducedMotion = useReducedMotion()

  const appsQuery = useQuery({
    queryKey: ['applications'],
    queryFn: ({ signal }) => api.applications(signal),
  })

  const profilesQuery = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
  })

  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
  })

  const apps = appsQuery.data ?? []
  const profiles = profilesQuery.data ?? []
  const accounts = accountsQuery.data ?? []

  const [appId, setAppId] = useState<string>(() => {
    const fromSession = peekPreselectedPlaygroundApp()
    if (fromSession) return fromSession
    if (typeof window !== 'undefined') {
      return new URLSearchParams(window.location.search).get('app') || ''
    }
    return ''
  })
  const [profile, setProfile] = useState<string>(search.profile ?? '')
  const [mode, setMode] = useState<PlayMode>('chat')
  const [modeTouched, setModeTouched] = useState(false)
  const appliedSearchProfileRef = useRef<string | undefined>(undefined)

  // Key remembered per app in sessionStorage
  const [savedKey, setSavedKey] = useState<string>(() => getRememberedAppKey(appId))
  const [keyInput, setKeyInput] = useState<string>('')
  const [editingKey, setEditingKey] = useState<boolean>(false)

  // Conversation & execution state
  const [messages, setMessages] = useState<ChatMessage[]>([])
  const [streamingContent, setStreamingContent] = useState('')
  const [promptText, setPromptText] = useState('')
  const [lastPrompt, setLastPrompt] = useState('')
  const [attachedFiles, setAttachedFiles] = useState<AttachedFileItem[]>([])
  const [dragOver, setDragOver] = useState(false)

  const [inspectorOpen, setInspectorOpen] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [events, setEvents] = useState<PlaygroundEvent[]>([])
  const [runStatus, setRunStatus] = useState<string | null>(null)
  const [taskId, setTaskId] = useState('')
  const [pendingQuestion, setPendingQuestion] = useState<string | null>(null)
  const [questionReply, setQuestionReply] = useState('')
  const [sendingQuestion, setSendingQuestion] = useState(false)
  const [questionError, setQuestionError] = useState<string | null>(null)
  const [requestId, setRequestId] = useState('')
  const [elapsedMs, setElapsedMs] = useState<number | null>(null)
  const [resultUsage, setResultUsage] = useState<{
    inputTokens?: number
    outputTokens?: number
  }>({})
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null)

  const controllerRef = useRef<AbortController | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const threadEndRef = useRef<HTMLDivElement>(null)
  const [orbActive, setOrbActive] = useState(false)
  const [beamActive, setBeamActive] = useState(false)

  // Libraries.dev placement rules: Thinking Orb >= 2s wait, Border Beam > 3s wait.
  useEffect(() => {
    if (!busy) {
      setOrbActive(false)
      setBeamActive(false)
      return
    }
    const orbTimer = window.setTimeout(() => setOrbActive(true), 2000)
    const beamTimer = window.setTimeout(() => setBeamActive(true), 3000)
    return () => {
      window.clearTimeout(orbTimer)
      window.clearTimeout(beamTimer)
    }
  }, [busy])

  useEffect(() => {
    clearPreselectedPlaygroundApp()
  }, [])

  // Default app selection when apps load
  useEffect(() => {
    if (!apps.length) return
    if (appId && apps.some((a) => a.id === appId)) return
    setAppId(apps[0].id)
  }, [apps, appId])

  // Sync remembered key whenever selected app changes
  useEffect(() => {
    const remembered = getRememberedAppKey(appId)
    setSavedKey(remembered)
    setKeyInput('')
    setEditingKey(false)
  }, [appId])

  // Default profile selection & infer mode when profile comes from URL
  useEffect(() => {
    if (!profiles.length) return
    if (
      search.profile &&
      appliedSearchProfileRef.current !== search.profile &&
      profiles.some((p) => p.name === search.profile)
    ) {
      appliedSearchProfileRef.current = search.profile
      setProfile(search.profile)
      if (!modeTouched) {
        const matched = profiles.find((p) => p.name === search.profile)
        if (matched?.kind === 'agent') setMode('task')
      }
      return
    }
    if (!profile || !profiles.some((p) => p.name === profile)) {
      setProfile(profiles[0].name)
    }
  }, [profiles, search.profile, profile, modeTouched])

  useEffect(() => {
    threadEndRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' })
  }, [messages.length, streamingContent])

  useEffect(() => {
    if (!copiedMsgId) return
    const timer = window.setTimeout(() => setCopiedMsgId(null), 1600)
    return () => window.clearTimeout(timer)
  }, [copiedMsgId])

  const effectiveKey = savedKey || keyInput.trim()
  const showKeyField = Boolean(appId) && (!savedKey || editingKey)
  const selectedAppName = apps.find((a) => a.id === appId)?.name ?? ''
  const { engines: registryEngines } = useEngineRegistry()
  const selectedProfileObj = profiles.find((p) => p.name === profile)
  const profileSupportsVision = profileSupportsCapability(selectedProfileObj, registryEngines, 'vision')

  function pushEvent(type: string, data: string) {
    setEvents((prev) => [
      ...prev.slice(-80),
      { id: nextId('ev'), type, data, timestamp: Date.now() },
    ])
  }

  function handleSaveKey() {
    const trimmed = keyInput.trim()
    if (!appId || !trimmed) return
    setRememberedAppKey(appId, trimmed)
    setSavedKey(trimmed)
    setKeyInput('')
    setEditingKey(false)
    toast.success(`Key remembered for ${selectedAppName || 'this app'} in this session`)
  }

  function handleClearKey() {
    if (!appId) return
    clearRememberedAppKey(appId)
    setSavedKey('')
    setKeyInput('')
    setEditingKey(true)
  }

  async function uploadSingleAttachment(localId: string, file: File, keyToUse: string) {
    setAttachedFiles((prev) =>
      prev.map((item) =>
        item.localId === localId ? { ...item, status: 'uploading', error: undefined } : item,
      ),
    )
    try {
      const uploaded = await uploadFilesToGateway(keyToUse, [file])
      const descriptor = uploaded[0]
      setAttachedFiles((prev) =>
        prev.map((item) =>
          item.localId === localId
            ? {
                ...item,
                status: 'uploaded',
                uploadedId: descriptor?.id,
              }
            : item,
        ),
      )
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Upload failed'
      setAttachedFiles((prev) =>
        prev.map((item) =>
          item.localId === localId ? { ...item, status: 'error', error: msg } : item,
        ),
      )
      toast.error(`Failed to upload ${file.name}: ${msg}`)
    }
  }

  function handleAddFiles(fileList: FileList | null) {
    if (!fileList || fileList.length === 0) return
    if (mode !== 'task') {
      setMode('task')
      setModeTouched(true)
      toast.info('Switched to Agent task mode for file attachments')
    }

    const incoming = Array.from(fileList)
    const keyToUse = effectiveKey

    const newItems: AttachedFileItem[] = incoming.map((file) => ({
      localId: nextId('file'),
      file,
      name: file.name,
      size: file.size,
      status: keyToUse ? 'uploading' : 'pending',
    }))

    setAttachedFiles((prev) => [...prev, ...newItems])

    if (keyToUse) {
      for (const item of newItems) {
        void uploadSingleAttachment(item.localId, item.file, keyToUse)
      }
    }
  }

  function removeAttachment(localId: string) {
    const target = attachedFiles.find((f) => f.localId === localId)
    setAttachedFiles((prev) => prev.filter((f) => f.localId !== localId))
    if (target?.uploadedId && effectiveKey) {
      void fetch(`/v1/files/${encodeURIComponent(target.uploadedId)}`, {
        method: 'DELETE',
        headers: { Authorization: `Bearer ${effectiveKey}` },
      }).catch(() => {
        /* best effort cleanup */
      })
    }
  }

  async function streamTaskEvents(keyToUse: string, id: string, signal: AbortSignal) {
    try {
      const response = await api.taskEvents(keyToUse, id, signal)
      if (!response.ok || !response.body) {
        throw await parseErrorResponse(response)
      }
      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''

      while (!signal.aborted) {
        const part = await reader.read()
        if (part.done) break
        buffer += decoder.decode(part.value, { stream: true })
        const chunks = buffer.split(/\r?\n\r?\n/)
        buffer = chunks.pop() ?? ''

        for (const chunk of chunks) {
          if (!chunk.trim()) continue
          const lines = chunk.split(/\r?\n/)
          const type =
            lines
              .find((l) => l.startsWith('event:'))
              ?.slice(6)
              .trim() || 'event'
          const dataLines = lines
            .filter((l) => l.startsWith('data:'))
            .map((l) => l.slice(5).trimStart())
          const data = dataLines.join('\n')

          pushEvent(type, data)

          if (type === 'delta') {
            try {
              const parsed = JSON.parse(data) as { text?: string }
              if (typeof parsed.text === 'string') {
                setStreamingContent((prev) => prev + parsed.text)
              }
            } catch {
              // ignore malformed delta
            }
          } else if (type === 'attempt_started') {
            setRunStatus('running')
          } else if (type === 'question') {
            let promptMsg = 'The agent is waiting for your input.'
            try {
              const parsed = JSON.parse(data) as Record<string, unknown>
              const candidate =
                (typeof parsed.text === 'string' && parsed.text) ||
                (typeof parsed.question === 'string' && parsed.question) ||
                (typeof parsed.prompt === 'string' && parsed.prompt) ||
                (typeof parsed.message === 'string' && parsed.message)
              if (candidate) promptMsg = candidate
            } catch {
              if (data.trim()) promptMsg = data.trim()
            }
            setPendingQuestion(promptMsg)
            setQuestionError(null)
          } else if (type === 'input' || type === 'completed' || type === 'result' || type === 'failed') {
            setPendingQuestion(null)
          }
        }
      }
    } catch (err) {
      if ((err as Error).name !== 'AbortError') {
        pushEvent('stream_error', err instanceof Error ? err.message : 'Event stream closed')
      }
    }
  }

  async function runPrompt(overridePrompt?: string) {
    const text = (overridePrompt ?? promptText).trim()
    const keyToUse = effectiveKey
    if (busy || !appId || !keyToUse || !profile || !text) return

    // Remember key in sessionStorage once used
    if (keyInput.trim() && keyInput.trim() !== savedKey) {
      setRememberedAppKey(appId, keyToUse)
      setSavedKey(keyToUse)
      setKeyInput('')
      setEditingKey(false)
    }

    const controller = new AbortController()
    controllerRef.current = controller

    const userMessage: ChatMessage = {
      id: nextId('msg'),
      role: 'user',
      content: text,
    }
    const nextThread = [...messages, userMessage]

    if (overridePrompt === undefined) {
      setPromptText('')
    }
    setLastPrompt(text)
    setMessages(nextThread)
    setStreamingContent('')
    setError(null)
    setEvents([])
    setTaskId('')
    setPendingQuestion(null)
    setQuestionReply('')
    setQuestionError(null)
    setRequestId('')
    setResultUsage({})
    setRunStatus('running')
    setElapsedMs(null)
    setBusy(true)

    const began = Date.now()
    let streamed = ''
    let gotPartial = false

    try {
      if (mode === 'chat') {
        pushEvent('submitted', JSON.stringify({ model: profile, stream: true }))

        const response = await api.chat(
          keyToUse,
          {
            model: profile,
            messages: nextThread.map((m) => ({ role: m.role, content: m.content })),
            stream: true,
          },
          controller.signal,
        )

        const reqIdHeader = response.headers.get('X-Request-ID') || ''
        if (reqIdHeader) setRequestId(reqIdHeader)

        if (!response.ok) {
          throw await parseErrorResponse(response)
        }

        const contentType = response.headers.get('content-type') || ''
        if (contentType.includes('application/json')) {
          const json = (await response.json()) as {
            id?: string
            model?: string
            choices?: { message?: { content?: string } }[]
            usage?: { prompt_tokens?: number; completion_tokens?: number }
          }
          const fullText = json.choices?.[0]?.message?.content ?? ''
          if (json.usage) {
            setResultUsage({
              inputTokens: json.usage.prompt_tokens,
              outputTokens: json.usage.completion_tokens,
            })
            pushEvent('usage', JSON.stringify(json.usage))
          }
          pushEvent('completed', JSON.stringify({ id: json.id, model: json.model }))
          setMessages([
            ...nextThread,
            { id: nextId('msg'), role: 'assistant', content: fullText },
          ])
          setRunStatus('succeeded')
        } else {
          const reader = response.body?.getReader()
          if (!reader) throw new Error('Response stream is unavailable.')
          const decoder = new TextDecoder()
          let buffer = ''

          while (true) {
            const part = await reader.read()
            if (part.done) break
            buffer += decoder.decode(part.value, { stream: true })
            const chunks = buffer.split(/\r?\n\r?\n/)
            buffer = chunks.pop() ?? ''

            for (const chunk of chunks) {
              for (const line of chunk.split(/\r?\n/)) {
                if (!line.startsWith('data:')) continue
                const raw = line.slice(5).trim()
                if (!raw || raw === '[DONE]') continue
                let ev: Record<string, unknown>
                try {
                  ev = JSON.parse(raw) as Record<string, unknown>
                } catch {
                  continue
                }
                if (ev.error && typeof ev.error === 'object') {
                  const errBody = ev.error as {
                    message?: string
                    type?: string
                    request_id?: string
                    details?: unknown
                  }
                  throw new ApiError(
                    errBody.message || 'Chat stream failed',
                    response.status,
                    errBody.type || 'stream_error',
                    errBody.request_id || reqIdHeader || undefined,
                    errBody.details,
                  )
                }
                if (ev.usage && typeof ev.usage === 'object') {
                  const u = ev.usage as {
                    prompt_tokens?: number
                    completion_tokens?: number
                  }
                  setResultUsage({
                    inputTokens: u.prompt_tokens,
                    outputTokens: u.completion_tokens,
                  })
                  pushEvent('usage', JSON.stringify(u))
                }
                const choices = Array.isArray(ev.choices)
                  ? (ev.choices as {
                      delta?: { content?: string }
                      finish_reason?: string | null
                    }[])
                  : []
                const deltaText = choices[0]?.delta?.content
                if (typeof deltaText === 'string' && deltaText.length > 0) {
                  gotPartial = true
                  streamed += deltaText
                  setStreamingContent(streamed)
                }
                if (choices[0]?.finish_reason) {
                  pushEvent(
                    'completed',
                    JSON.stringify({ id: ev.id, model: ev.model }),
                  )
                }
              }
            }
          }

          setMessages([
            ...nextThread,
            { id: nextId('msg'), role: 'assistant', content: streamed },
          ])
          setStreamingContent('')
          setRunStatus('succeeded')
        }
      } else {
        // Agent task mode: upload any pending files via /v1/files, then send file_ids
        const pendingItems = attachedFiles.filter((f) => f.status === 'pending' || f.status === 'error')
        const resolvedFileIds = attachedFiles
          .map((f) => f.uploadedId)
          .filter((id): id is string => Boolean(id))

        if (pendingItems.length > 0) {
          const uploaded = await uploadFilesToGateway(
            keyToUse,
            pendingItems.map((p) => p.file),
            controller.signal,
          )
          for (const item of uploaded) {
            resolvedFileIds.push(item.id)
          }
          setAttachedFiles((prev) =>
            prev.map((item) => {
              const idx = pendingItems.findIndex((p) => p.localId === item.localId)
              if (idx === -1) return item
              return {
                ...item,
                status: 'uploaded',
                uploadedId: uploaded[idx]?.id,
                error: undefined,
              }
            }),
          )
        }

        const taskPayload = {
          profile,
          input: {
            instructions: text,
            ...(resolvedFileIds.length > 0 ? { file_ids: resolvedFileIds } : {}),
          },
        }

        const res = await fetch('/v1/tasks', {
          method: 'POST',
          headers: {
            Authorization: `Bearer ${keyToUse}`,
            'Content-Type': 'application/json',
          },
          body: JSON.stringify(taskPayload),
          signal: controller.signal,
        })

        const reqIdHeader = res.headers.get('X-Request-ID') || ''
        if (reqIdHeader) setRequestId(reqIdHeader)
        if (!res.ok) throw await parseErrorResponse(res)

        let task = (await res.json()) as {
          id: string
          status: string
          duration_ms?: number
          result?: {
            text?: string
            input_tokens?: number
            output_tokens?: number
            files?: { name: string; size: number }[]
          }
          error?: { message?: string; type?: string }
        }

        setTaskId(task.id)
        setRunStatus(task.status)
        pushEvent('submitted', task.id)
        setAttachedFiles([])

        const eventController = new AbortController()
        void streamTaskEvents(keyToUse, task.id, eventController.signal)

        while (['queued', 'running'].includes(task.status)) {
          if (controller.signal.aborted) break
          await new Promise((resolve) => window.setTimeout(resolve, 1200))
          if (controller.signal.aborted) break
          const check = await api.getTask(keyToUse, task.id, controller.signal)
          if (!check.ok) throw await parseErrorResponse(check)
          task = (await check.json()) as typeof task
          setRunStatus(task.status)
        }

        eventController.abort()
        setElapsedMs(task.duration_ms ?? Date.now() - began)

        if (task.result) {
          setResultUsage({
            inputTokens: task.result.input_tokens,
            outputTokens: task.result.output_tokens,
          })
          const finalText =
            typeof task.result.text === 'string' && task.result.text
              ? task.result.text
              : JSON.stringify(task.result, null, 2)
          setMessages([
            ...nextThread,
            {
              id: nextId('msg'),
              role: 'assistant',
              content: finalText,
              artifacts: task.result.files,
              taskId: task.id,
            },
          ])
          setStreamingContent('')
        }

        if (['failed', 'timed_out', 'cancelled', 'canceled'].includes(task.status)) {
          const errMessage = task.error?.message || `Task ${task.status.replaceAll('_', ' ')}.`
          setError(new Error(errMessage))
          if (!task.result && streamed) {
            setMessages([
              ...nextThread,
              { id: nextId('msg'), role: 'assistant', content: streamed, incomplete: true, taskId: task.id },
            ])
          }
        }
      }
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        setRunStatus('cancelled')
        const partialText = streamed || streamingContent
        if (partialText) {
          setMessages([
            ...nextThread,
            {
              id: nextId('msg'),
              role: 'assistant',
              content: partialText,
              incomplete: true,
            },
          ])
        }
        setStreamingContent('')
      } else {
        setError(err)
        setRunStatus('failed')
        if (gotPartial && streamed) {
          setMessages([
            ...nextThread,
            { id: nextId('msg'), role: 'assistant', content: streamed, incomplete: true },
          ])
          setStreamingContent('')
        }
      }
    } finally {
      setElapsedMs((prev) => prev ?? Date.now() - began)
      setBusy(false)
      setPendingQuestion(null)
      controllerRef.current = null
    }
  }

  async function handleSendQuestionReply(e: FormEvent) {
    e.preventDefault()
    const text = questionReply.trim()
    if (!text || !taskId || !effectiveKey || sendingQuestion) return
    setSendingQuestion(true)
    setQuestionError(null)
    try {
      const res = await api.sendTaskInput(effectiveKey, taskId, text)
      if (!res.ok) {
        throw await parseErrorResponse(res)
      }
      setQuestionReply('')
      setPendingQuestion(null)
      toast.success('Input sent to task')
    } catch (err) {
      setQuestionError(err instanceof Error ? err.message : 'Failed to send input')
    } finally {
      setSendingQuestion(false)
    }
  }

  async function handleStop() {
    controllerRef.current?.abort()
    if (mode === 'task' && taskId && effectiveKey) {
      try {
        await api.cancelTask(effectiveKey, taskId)
        toast.info('Task cancellation requested')
      } catch (err) {
        toast.error(err instanceof Error ? err.message : 'Could not cancel task')
      }
    }
  }

  async function copyMessage(msg: ChatMessage) {
    try {
      await navigator.clipboard.writeText(msg.content)
      setCopiedMsgId(msg.id)
      toast.success('Response copied')
    } catch {
      toast.error('Could not copy response')
    }
  }

  function clearConversation() {
    if (busy) return
    setMessages([])
    setStreamingContent('')
    setEvents([])
    setTaskId('')
    setPendingQuestion(null)
    setQuestionReply('')
    setQuestionError(null)
    setRequestId('')
    setRunStatus(null)
    setElapsedMs(null)
    setResultUsage({})
    setError(null)
  }

  const anyUploading = attachedFiles.some((f) => f.status === 'uploading')
  const canSend =
    !busy &&
    !anyUploading &&
    Boolean(appId) &&
    Boolean(effectiveKey) &&
    Boolean(profile) &&
    promptText.trim().length > 0

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!canSend) return
    void runPrompt()
  }

  const lastAssistantIdx = [...messages]
    .reverse()
    .findIndex((m) => m.role === 'assistant')
  const latestAssistantIndex =
    lastAssistantIdx === -1 ? -1 : messages.length - 1 - lastAssistantIdx

  return (
    <>
      <PageHeader
        title="Playground"
        description="Test chat and agent task requests with real app keys, routing profiles, and live event streams."
        action={
          <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-2)' }}>
            {messages.length > 0 && !busy && (
              <Button variant="ghost" size="sm" onClick={clearConversation}>
                Clear thread
              </Button>
            )}
            <Button
              variant="secondary"
              icon={<PanelRight size={15} />}
              onClick={() => setInspectorOpen((prev) => !prev)}
            >
              {inspectorOpen ? 'Hide inspector' : 'Show inspector'}
            </Button>
          </div>
        }
      />

      {Boolean(appsQuery.error) && (
        <ErrorCard
          title="Could not load apps"
          error={appsQuery.error}
          onRetry={() => void appsQuery.refetch()}
        />
      )}

      {Boolean(profilesQuery.error) && (
        <ErrorCard
          title="Could not load profiles"
          error={profilesQuery.error}
          onRetry={() => void profilesQuery.refetch()}
        />
      )}

      <div className="g-play-shell">
        {/* Top bar */}
        <Card>
          <div className="g-form-stack">
            <div className="g-play-topbar">
              <Field label="App" htmlFor="playground-app">
                {appsQuery.isLoading ? (
                  <Skeleton height={38} />
                ) : (
                  <Select
                    id="playground-app"
                    label="App"
                    value={appId}
                    placeholder="Select an app"
                    onChange={setAppId}
                    options={apps.map((a) => ({
                      value: a.id,
                      label: a.disabled ? `${a.name} (disabled)` : a.name,
                    }))}
                  />
                )}
              </Field>

              <Field label="Profile" htmlFor="playground-profile">
                {profilesQuery.isLoading ? (
                  <Skeleton height={38} />
                ) : (
                  <Select
                    id="playground-profile"
                    label="Profile"
                    value={profile}
                    placeholder="Select a profile"
                    onChange={setProfile}
                    options={profiles.map((p) => ({
                      value: p.name,
                      label: p.name,
                    }))}
                  />
                )}
              </Field>

              <Field
                label="Mode"
                hint={
                  mode === 'chat'
                    ? 'Streaming /v1/chat/completions turn'
                    : mode === 'task'
                      ? 'Async /v1/tasks run with files & trace'
                      : 'Images (/v1/images/generations) & audio (/v1/audio/transcriptions)'
                }
              >
                <SegmentedControl<PlayMode>
                  ariaLabel="Execution mode"
                  value={mode}
                  onChange={(next) => {
                    setMode(next)
                    setModeTouched(true)
                  }}
                  options={[
                    { value: 'chat', label: 'Chat', icon: <MessageSquare size={13} /> },
                    { value: 'task', label: 'Agent task', icon: <Bot size={13} /> },
                    { value: 'media', label: 'Media', icon: <ImageIcon size={13} /> },
                  ]}
                />
              </Field>
            </div>

            {selectedProfileObj?.kind === 'agent' && mode === 'chat' && (
              <div className="g-notice-inline is-info">
                <span className="g-notice-lead">
                  <span>
                    <strong>{selectedProfileObj.name}</strong> is an agent profile. Switch Mode to{' '}
                    <strong>Agent task</strong> to run multi-step tasks and inspect timelines.
                  </span>
                </span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => {
                    setMode('task')
                    setModeTouched(true)
                  }}
                >
                  Use Agent task
                </Button>
              </div>
            )}

            {!appsQuery.isLoading && apps.length === 0 && (
              <div className="g-notice-inline is-warn">
                <span className="g-notice-lead">
                  <span>
                    Create an app and API key before sending requests.{' '}
                    <Link to="/apps" className="g-inline-link">
                      Go to Apps
                    </Link>
                  </span>
                </span>
              </div>
            )}

            {!profilesQuery.isLoading && profiles.length === 0 && (
              <div className="g-notice-inline is-warn">
                <span className="g-notice-lead">
                  <span>
                    Create a routing profile before sending requests.{' '}
                    <Link to="/profiles" className="g-inline-link">
                      Go to Profiles
                    </Link>
                  </span>
                </span>
              </div>
            )}

            {showKeyField ? (
              <div className="g-play-key-banner">
                <div className="g-play-key-field">
                  <Field
                    label="Paste a key for this app"
                    htmlFor="playground-app-key"
                    hint={
                      <>
                        Remembered per app for this browser session.{' '}
                        <Link
                          to="/apps/$appId"
                          params={{ appId }}
                          search={{ tab: 'keys' }}
                          className="g-inline-link"
                        >
                          Create one in {selectedAppName || 'app'} Keys
                        </Link>
                      </>
                    }
                  >
                    <TextInput
                      id="playground-app-key"
                      type="password"
                      allowReveal
                      autoComplete="off"
                      iconLeft={<KeyRound size={14} />}
                      value={keyInput}
                      onChange={(e) => setKeyInput(e.target.value)}
                      placeholder="gwk_…"
                    />
                  </Field>
                </div>
                <div style={{ display: 'flex', gap: 'var(--space-2)' }}>
                  {editingKey && savedKey && (
                    <Button
                      variant="ghost"
                      size="md"
                      onClick={() => {
                        setEditingKey(false)
                        setKeyInput('')
                      }}
                    >
                      Cancel
                    </Button>
                  )}
                  <Button
                    variant="secondary"
                    size="md"
                    disabled={!keyInput.trim()}
                    onClick={handleSaveKey}
                  >
                    Remember key
                  </Button>
                </div>
              </div>
            ) : appId && savedKey ? (
              <div className="g-play-key-pill">
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <KeyRound size={13} aria-hidden="true" />
                  <span>
                    Using remembered key <code className="g-mono">{savedKey.slice(0, 8)}••••</code>{' '}
                    for {selectedAppName || 'this app'}
                  </span>
                </span>
                <div style={{ display: 'flex', gap: 'var(--space-2)' }}>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setKeyInput('')
                      setEditingKey(true)
                    }}
                  >
                    Change
                  </Button>
                  <Button size="sm" variant="ghost" onClick={handleClearKey}>
                    Forget
                  </Button>
                </div>
              </div>
            ) : null}
          </div>
        </Card>

        {Boolean(error) && (
          <ErrorCard
            title={
              error instanceof ApiError && error.type === 'incompatible_profile'
                ? 'Incompatible profile capabilities'
                : 'Request failed'
            }
            error={error}
            onRetry={() => {
              if (busy) return
              if (lastPrompt) void runPrompt(lastPrompt)
              else setError(null)
            }}
          />
        )}

        {mode === 'media' ? (
          <MediaPanel
            api={api}
            appId={appId}
            effectiveKey={effectiveKey}
            profile={profile}
            selectedProfile={selectedProfileObj}
            onSaveKeyIfTyped={() => {
              if (keyInput.trim() && keyInput.trim() !== savedKey) {
                setRememberedAppKey(appId, effectiveKey)
                setSavedKey(effectiveKey)
                setKeyInput('')
                setEditingKey(false)
              }
            }}
            onInspectorUpdate={({ status, busy: mediaBusy, requestId: reqId, elapsedMs: ms }) => {
              setRunStatus(status)
              setBusy(mediaBusy)
              if (reqId !== undefined) setRequestId(reqId)
              if (ms !== undefined) setElapsedMs(ms)
            }}
          />
        ) : (
        <div className={`g-play-grid${inspectorOpen ? '' : ' no-inspector'}`}>
          {/* Left pane: Conversation */}
          <section className="g-play-main" aria-label="Conversation">
            <Card className="g-play-thread-card">
              {messages.length === 0 && !streamingContent ? (
                <EmptyState
                  icon={<MessageSquare size={20} />}
                  title="Ready when you are"
                  description="Send a prompt below to test how this app and profile route requests."
                />
              ) : (
                <div className="g-play-messages">
                  {messages.map((msg, idx) => (
                    <div
                      key={msg.id}
                      className={`g-play-msg is-${msg.role}${msg.incomplete ? ' is-incomplete' : ''}`}
                    >
                      <div className="g-play-msg-head">
                        <span className="g-play-msg-role">
                          {msg.role === 'user' ? (
                            <>
                              <User size={14} aria-hidden="true" />
                              <span>You</span>
                            </>
                          ) : (
                            <>
                              <Bot size={14} aria-hidden="true" />
                              <span>Assistant</span>
                              {msg.incomplete && (
                                <StatusPill status="cancelled" label="Incomplete" />
                              )}
                            </>
                          )}
                        </span>

                        {msg.role === 'assistant' && (
                          <div className="g-play-msg-actions">
                            {msg.taskId && (
                              <Link
                                to="/activity/tasks/$taskId"
                                params={{ taskId: msg.taskId }}
                                className="g-inline-link"
                                style={{ fontSize: 'var(--text-xs)' }}
                              >
                                Inspect trace
                              </Link>
                            )}
                            <IconButton
                              aria-label="Copy response"
                              size="sm"
                              variant="ghost"
                              onClick={() => void copyMessage(msg)}
                            >
                              {copiedMsgId === msg.id ? (
                                <Check size={14} />
                              ) : (
                                <Copy size={14} />
                              )}
                            </IconButton>
                            {idx === latestAssistantIndex && lastPrompt && (
                              <Button
                                size="sm"
                                variant="ghost"
                                icon={<RotateCcw size={13} />}
                                disabled={busy}
                                onClick={() => void runPrompt(lastPrompt)}
                              >
                                Retry
                              </Button>
                            )}
                          </div>
                        )}
                      </div>

                      {msg.role === 'user' ? (
                        <div className="g-play-user-text">{msg.content}</div>
                      ) : (
                        <div className="g-play-markdown">
                          <Suspense fallback={<Skeleton height={24} />}>
                            <MarkdownView markdown={msg.content} />
                          </Suspense>
                        </div>
                      )}

                      {msg.artifacts && msg.artifacts.length > 0 && (
                        <div className="g-play-file-chips">
                          {msg.artifacts.map((art, aIdx) => (
                            <Badge key={`${art.name}-${aIdx}`} size="sm">
                              <FileText size={11} aria-hidden="true" />
                              {art.name}
                            </Badge>
                          ))}
                        </div>
                      )}
                    </div>
                  ))}

                  {(busy || streamingContent) && (
                    <div className="g-play-msg is-assistant">
                      <div className="g-play-msg-head">
                        <span className="g-play-msg-role">
                          {orbActive && !streamingContent ? (
                            <ThinkingOrb
                              state={mode === 'task' ? 'working' : 'composing'}
                              size={20}
                              aria-hidden="true"
                            />
                          ) : (
                            <Bot size={14} aria-hidden="true" />
                          )}
                          <span>Assistant</span>
                          <StatusPill status="running" label="Streaming" />
                        </span>
                      </div>
                      <div className="g-play-markdown">
                        {streamingContent ? (
                          <>
                            <Suspense fallback={<span>{streamingContent}</span>}>
                              <MarkdownView markdown={streamingContent} />
                            </Suspense>
                            <span className="g-play-cursor" aria-hidden="true" />
                          </>
                        ) : (
                          <span className="g-field-hint">
                            Waiting for response
                            <span className="g-play-cursor" aria-hidden="true" />
                          </span>
                        )}
                      </div>
                      {pendingQuestion && taskId && runStatus === 'running' && (
                        <form
                          onSubmit={handleSendQuestionReply}
                          className="g-play-question-box"
                          style={{
                            marginTop: '12px',
                            padding: '12px',
                            borderRadius: 'var(--radius-md)',
                            border: '1px solid var(--border-strong)',
                            background: 'var(--surface-2)',
                          }}
                        >
                          <div className="g-row g-gap-2" style={{ alignItems: 'center', marginBottom: '8px' }}>
                            <HelpCircle size={14} style={{ color: 'var(--warn)', flexShrink: 0 }} aria-hidden="true" />
                            <strong className="g-text-sm">Agent question</strong>
                          </div>
                          <p className="g-text-sm" style={{ margin: '0 0 8px' }}>
                            {pendingQuestion}
                          </p>
                          <div className="g-row g-gap-2" style={{ alignItems: 'center' }}>
                            <TextInput
                              aria-label="Reply to agent question"
                              value={questionReply}
                              onChange={(e) => setQuestionReply(e.target.value)}
                              placeholder="Type your reply..."
                              disabled={sendingQuestion}
                              style={{ flex: 1 }}
                            />
                            <Button
                              type="submit"
                              variant="primary"
                              size="sm"
                              disabled={!questionReply.trim() || sendingQuestion}
                            >
                              <Send size={13} aria-hidden="true" />
                              {sendingQuestion ? 'Sending…' : 'Send reply'}
                            </Button>
                          </div>
                          {questionError && (
                            <p className="g-text-xs" style={{ color: 'var(--danger)', margin: '6px 0 0' }}>
                              {questionError}
                            </p>
                          )}
                        </form>
                      )}
                    </div>
                  )}

                  <div ref={threadEndRef} />
                </div>
              )}
            </Card>

            {/* Composer */}
            <BorderBeam
              size="md"
              colorVariant="ocean"
              theme={resolvedTheme}
              active={beamActive && !reducedMotion}
              strength={0.75}
            >
              <form
                className={`g-play-composer${dragOver ? ' is-drag-over' : ''}`}
                onSubmit={handleSubmit}
                onDragOver={(e) => {
                  e.preventDefault()
                  setDragOver(true)
                }}
                onDragLeave={(e) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node)) {
                    setDragOver(false)
                  }
                }}
                onDrop={(e) => {
                  e.preventDefault()
                  setDragOver(false)
                  handleAddFiles(e.dataTransfer.files)
                }}
              >
                <textarea
                  aria-label="Prompt"
                  aria-busy={busy}
                  className="g-play-composer-input"
                  rows={3}
                  value={promptText}
                  onChange={(e) => setPromptText(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                      e.preventDefault()
                      if (canSend) void runPrompt()
                    }
                  }}
                  placeholder={
                    mode === 'chat'
                      ? 'Ask a question or test a prompt…'
                      : 'Describe a task for the agent… (drop files here to attach)'
                  }
                />

                {attachedFiles.length > 0 && (
                  <div className="g-play-file-chips" aria-label="Attached files">
                    {attachedFiles.map((item) => (
                      <span
                        key={item.localId}
                        className={`g-play-file-chip${item.status === 'error' ? ' is-error' : ''}`}
                        title={item.error || item.name}
                      >
                        {item.status === 'uploading' ? (
                          <LoaderCircle size={12} className="g-spin" aria-hidden="true" />
                        ) : (
                          <FileText size={12} aria-hidden="true" />
                        )}
                        <span>{item.name}</span>
                        {item.status === 'pending' && (
                          <span className="g-field-hint">· uploads on send</span>
                        )}
                        <button
                          type="button"
                          className="g-copy-btn"
                          aria-label={`Remove ${item.name}`}
                          onClick={() => removeAttachment(item.localId)}
                        >
                          <X size={12} />
                        </button>
                      </span>
                    ))}
                  </div>
                )}

                <div className="g-play-composer-foot">
                  <div className="g-play-composer-tools">
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      aria-label="Attach files"
                      className="g-file-input-hidden"
                      onChange={(e) => {
                        handleAddFiles(e.target.files)
                        e.currentTarget.value = ''
                      }}
                    />
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={!profileSupportsVision}
                      title={!profileSupportsVision ? 'Selected profile targets lack vision/image capability' : undefined}
                      icon={<Paperclip size={13} />}
                      onClick={() => fileInputRef.current?.click()}
                    >
                      Attach files
                    </Button>
                    <span>
                      {profileSupportsVision ? (
                        <>
                          <Kbd>⌘</Kbd> <Kbd>↵</Kbd> to send · drop files to attach
                        </>
                      ) : (
                        'Profile lacks vision support for image attachments'
                      )}
                    </span>
                  </div>

                  {busy ? (
                    <Button
                      type="button"
                      variant="danger"
                      icon={<Square size={13} />}
                      onClick={() => void handleStop()}
                    >
                      Stop
                    </Button>
                  ) : (
                    <Button
                      type="submit"
                      variant="primary"
                      icon={<Send size={14} />}
                      disabled={!canSend}
                    >
                      {mode === 'chat' ? 'Send' : 'Run task'}
                    </Button>
                  )}
                </div>
              </form>
            </BorderBeam>
          </section>

          {/* Right pane: Inspector */}
          {inspectorOpen && (
            <PlaygroundInspector
              mode={mode === 'task' ? 'task' : 'chat'}
              appName={selectedAppName}
              profile={profile}
              taskId={taskId}
              requestId={requestId}
              status={runStatus}
              busy={busy}
              elapsedMs={elapsedMs}
              events={events}
              accounts={accounts}
              resultUsage={resultUsage}
            />
          )}
        </div>
        )}
      </div>
    </>
  )
}
