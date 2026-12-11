import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import {
  AudioLines,
  Check,
  Copy,
  Download,
  Image as ImageIcon,
  LoaderCircle,
  Sparkles,
  Upload,
  X,
} from 'lucide-react'
import { toast } from 'sonner'
import {
  ApiError,
  parseProviderError,
  type Api,
  type ImageGenerationItem,
  type ImageGenerationRequest,
  type ImageGenerationResponse,
  type Profile,
  type TranscriptionResponse,
  type TranscriptionSegment,
} from '../../api'
import {
  Badge,
  Button,
  Card,
  CodeBlock,
  EmptyState,
  ErrorCard,
  Field,
  SegmentedControl,
  Select,
  StatusPill,
  TextInput,
} from '../../components'
import { formatDuration } from '../activity/format'

type MediaTab = 'image' | 'audio'

interface MediaResultHistoryItem {
  id: string
  kind: 'image' | 'audio'
  profile: string
  summary: string
  createdAt: number
  durationMs: number
  images?: { src: string; revisedPrompt?: string }[]
  transcript?: string
  audioSrc?: string
}

export interface MediaPanelProps {
  api: Api
  appId: string
  effectiveKey: string
  profile: string
  selectedProfile?: Profile
  onSaveKeyIfTyped?: () => void
  onInspectorUpdate?: (update: {
    kind: 'image' | 'audio'
    status: string | null
    busy: boolean
    requestId?: string
    elapsedMs?: number | null
  }) => void
}

const IMAGE_SIZES = [
  { value: 'auto', label: 'Default (provider)' },
  { value: '1024x1024', label: '1024 × 1024 (Square)' },
  { value: '1024x1536', label: '1024 × 1536 (Portrait)' },
  { value: '1536x1024', label: '1536 × 1024 (Landscape)' },
  { value: '512x512', label: '512 × 512' },
  { value: '256x256', label: '256 × 256' },
]

const IMAGE_COUNTS = [
  { value: '1', label: '1 image' },
  { value: '2', label: '2 images' },
  { value: '3', label: '3 images' },
  { value: '4', label: '4 images' },
]

const IMAGE_FORMATS = [
  { value: 'default', label: 'Default' },
  { value: 'url', label: 'Hosted URL (url)' },
  { value: 'b64_json', label: 'Inline base64 (b64_json)' },
]

const IMAGE_QUALITY = [
  { value: 'default', label: 'Default' },
  { value: 'standard', label: 'standard' },
  { value: 'hd', label: 'hd' },
  { value: 'high', label: 'high' },
  { value: 'medium', label: 'medium' },
  { value: 'low', label: 'low' },
]

const AUDIO_FORMATS = [
  { value: 'json', label: 'JSON (json)' },
  { value: 'text', label: 'Plain text (text)' },
  { value: 'verbose_json', label: 'Verbose JSON (timestamps)' },
  { value: 'srt', label: 'Subtitles (srt)' },
  { value: 'vtt', label: 'WebVTT (vtt)' },
]

function imageItemSrc(item: ImageGenerationItem): string {
  if (item.url) return item.url
  if (item.b64_json) {
    if (item.b64_json.startsWith('data:')) return item.b64_json
    return `data:image/png;base64,${item.b64_json}`
  }
  return ''
}

function downloadDataOrUrl(src: string, filename: string) {
  const link = document.createElement('a')
  link.href = src
  link.download = filename
  link.target = '_blank'
  link.rel = 'noreferrer'
  document.body.appendChild(link)
  link.click()
  link.remove()
}

function downloadText(text: string, filename: string, mime = 'text/plain;charset=utf-8') {
  const blob = new Blob([text], { type: mime })
  const url = URL.createObjectURL(blob)
  downloadDataOrUrl(url, filename)
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function renderProviderErrorDetails(err: unknown): Record<string, unknown> | null {
  if (!(err instanceof ApiError) || !err.details || typeof err.details !== 'object') {
    return null
  }
  const details = err.details as Record<string, unknown>
  if ('provider_error' in details) {
    return (details.provider_error && typeof details.provider_error === 'object'
      ? details.provider_error
      : { provider_error: details.provider_error }) as Record<string, unknown>
  }
  if ('raw' in details) {
    return { raw: details.raw }
  }
  return null
}

function formatAudioSeconds(sec?: number): string {
  if (typeof sec !== 'number' || !Number.isFinite(sec)) return ''
  const total = Math.max(0, sec)
  const mins = Math.floor(total / 60)
  const rem = (total % 60).toFixed(1).padStart(4, '0')
  return `${mins}:${rem}`
}

export function MediaPanel({
  api,
  appId,
  effectiveKey,
  profile,
  selectedProfile,
  onSaveKeyIfTyped,
  onInspectorUpdate,
}: MediaPanelProps) {
  const [mediaTab, setMediaTab] = useState<MediaTab>('image')

  // Image generation state
  const [imagePrompt, setImagePrompt] = useState('')
  const [imageSize, setImageSize] = useState('auto')
  const [imageCount, setImageCount] = useState('1')
  const [imageFormat, setImageFormat] = useState('default')
  const [imageQuality, setImageQuality] = useState('default')
  const [imageBusy, setImageBusy] = useState(false)
  const [imageError, setImageError] = useState<unknown>(null)
  const [imageResult, setImageResult] = useState<ImageGenerationResponse | null>(null)
  const [imageElapsedMs, setImageElapsedMs] = useState<number | null>(null)

  // Audio transcription state
  const [audioFile, setAudioFile] = useState<File | null>(null)
  const [audioPreviewUrl, setAudioPreviewUrl] = useState<string | null>(null)
  const [audioDragOver, setAudioDragOver] = useState(false)
  const [audioLanguage, setAudioLanguage] = useState('')
  const [audioPrompt, setAudioPrompt] = useState('')
  const [audioFormat, setAudioFormat] = useState('json')
  const [audioBusy, setAudioBusy] = useState(false)
  const [audioError, setAudioError] = useState<unknown>(null)
  const [transcriptText, setTranscriptText] = useState('')
  const [transcriptMeta, setTranscriptMeta] = useState<{
    language?: string
    duration?: number
    segments?: TranscriptionSegment[]
    rawJson?: string
  } | null>(null)
  const [audioElapsedMs, setAudioElapsedMs] = useState<number | null>(null)
  const [copiedTranscript, setCopiedTranscript] = useState(false)

  // Session history inside Playground
  const [history, setHistory] = useState<MediaResultHistoryItem[]>([])

  const audioInputRef = useRef<HTMLInputElement>(null)
  const imageAbortRef = useRef<AbortController | null>(null)
  const audioAbortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    if (!audioFile) {
      setAudioPreviewUrl(null)
      return
    }
    const url = URL.createObjectURL(audioFile)
    setAudioPreviewUrl(url)
    return () => {
      URL.revokeObjectURL(url)
    }
  }, [audioFile])

  useEffect(() => {
    if (!copiedTranscript) return
    const timer = window.setTimeout(() => setCopiedTranscript(false), 1800)
    return () => window.clearTimeout(timer)
  }, [copiedTranscript])

  const supportsMediaEngine = useMemo(() => {
    if (!selectedProfile || selectedProfile.targets.length === 0) return true
    return selectedProfile.targets.some(
      (t) => t.engine === 'openai' || t.engine === 'openai_compatible',
    )
  }, [selectedProfile])

  const generatedImages = useMemo(() => {
    return (imageResult?.data ?? [])
      .map((item, index) => ({
        index,
        src: imageItemSrc(item),
        url: item.url,
        b64Json: item.b64_json,
        revisedPrompt: item.revised_prompt,
      }))
      .filter((item) => Boolean(item.src))
  }, [imageResult])

  const canGenerateImage =
    !imageBusy && Boolean(appId) && Boolean(effectiveKey) && Boolean(profile) && imagePrompt.trim().length > 0

  const canTranscribeAudio =
    !audioBusy && Boolean(appId) && Boolean(effectiveKey) && Boolean(profile) && Boolean(audioFile)

  async function handleGenerateImage(e?: FormEvent) {
    e?.preventDefault()
    if (!canGenerateImage) return

    onSaveKeyIfTyped?.()
    imageAbortRef.current?.abort()
    const controller = new AbortController()
    imageAbortRef.current = controller

    const payload: ImageGenerationRequest = {
      model: profile,
      prompt: imagePrompt.trim(),
      n: Number(imageCount) || 1,
      ...(imageSize !== 'auto' ? { size: imageSize } : {}),
      ...(imageFormat === 'url' || imageFormat === 'b64_json'
        ? { response_format: imageFormat }
        : {}),
      ...(imageQuality !== 'default' ? { quality: imageQuality } : {}),
    }

    setImageBusy(true)
    setImageError(null)
    setImageElapsedMs(null)
    onInspectorUpdate?.({ kind: 'image', status: 'running', busy: true, elapsedMs: null })

    const began = Date.now()
    try {
      const res = await api.generateImage(effectiveKey, payload, controller.signal)
      const requestId = res.headers.get('X-Request-ID') || ''
      if (!res.ok) {
        throw await parseProviderError(res)
      }
      const data = (await res.json()) as ImageGenerationResponse
      const elapsed = Date.now() - began
      setImageResult(data)
      setImageElapsedMs(elapsed)
      onInspectorUpdate?.({
        kind: 'image',
        status: 'succeeded',
        busy: false,
        requestId,
        elapsedMs: elapsed,
      })

      const imgs = (data.data ?? [])
        .map((item) => ({ src: imageItemSrc(item), revisedPrompt: item.revised_prompt }))
        .filter((item) => Boolean(item.src))

      if (imgs.length > 0) {
        setHistory((prev) => [
          {
            id: `img-${Date.now()}`,
            kind: 'image',
            profile,
            summary: payload.prompt,
            createdAt: Date.now(),
            durationMs: elapsed,
            images: imgs,
          },
          ...prev.slice(0, 9),
        ])
      }
      toast.success(imgs.length === 1 ? 'Image generated' : `${imgs.length} images generated`)
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        onInspectorUpdate?.({ kind: 'image', status: 'cancelled', busy: false })
        return
      }
      const elapsed = Date.now() - began
      setImageError(err)
      setImageElapsedMs(elapsed)
      onInspectorUpdate?.({ kind: 'image', status: 'failed', busy: false, elapsedMs: elapsed })
    } finally {
      setImageBusy(false)
      imageAbortRef.current = null
    }
  }

  function handleSelectAudioFile(files: FileList | null) {
    if (!files || files.length === 0) return
    setAudioFile(files[0])
    setAudioError(null)
  }

  async function handleTranscribe(e?: FormEvent) {
    e?.preventDefault()
    if (!canTranscribeAudio || !audioFile) return

    onSaveKeyIfTyped?.()
    audioAbortRef.current?.abort()
    const controller = new AbortController()
    audioAbortRef.current = controller

    const form = new FormData()
    form.set('model', profile)
    form.set('file', audioFile)
    if (audioLanguage.trim()) form.set('language', audioLanguage.trim())
    if (audioPrompt.trim()) form.set('prompt', audioPrompt.trim())
    if (audioFormat) form.set('response_format', audioFormat)

    setAudioBusy(true)
    setAudioError(null)
    setAudioElapsedMs(null)
    onInspectorUpdate?.({ kind: 'audio', status: 'running', busy: true, elapsedMs: null })

    const began = Date.now()
    try {
      const res = await api.transcribeAudio(effectiveKey, form, controller.signal)
      const requestId = res.headers.get('X-Request-ID') || ''
      if (!res.ok) {
        throw await parseProviderError(res)
      }
      const elapsed = Date.now() - began
      const contentType = res.headers.get('content-type') || ''
      const rawText = await res.text()

      let nextText = rawText
      let nextMeta: NonNullable<typeof transcriptMeta> = {}
      if (contentType.includes('application/json') || audioFormat === 'json' || audioFormat === 'verbose_json') {
        try {
          const parsed = JSON.parse(rawText) as TranscriptionResponse
          nextText = typeof parsed.text === 'string' ? parsed.text : rawText
          nextMeta = {
            language: typeof parsed.language === 'string' ? parsed.language : undefined,
            duration: typeof parsed.duration === 'number' ? parsed.duration : undefined,
            segments: Array.isArray(parsed.segments) ? parsed.segments : undefined,
            rawJson: JSON.stringify(parsed, null, 2),
          }
        } catch {
          nextText = rawText
        }
      }

      setTranscriptText(nextText)
      setTranscriptMeta(nextMeta)
      setAudioElapsedMs(elapsed)
      onInspectorUpdate?.({
        kind: 'audio',
        status: 'succeeded',
        busy: false,
        requestId,
        elapsedMs: elapsed,
      })
      setHistory((prev) => [
        {
          id: `aud-${Date.now()}`,
          kind: 'audio',
          profile,
          summary: `${audioFile.name} · ${nextText.slice(0, 90)}${nextText.length > 90 ? '…' : ''}`,
          createdAt: Date.now(),
          durationMs: elapsed,
          transcript: nextText,
        },
        ...prev.slice(0, 9),
      ])
      toast.success('Audio transcribed')
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        onInspectorUpdate?.({ kind: 'audio', status: 'cancelled', busy: false })
        return
      }
      const elapsed = Date.now() - began
      setAudioError(err)
      setAudioElapsedMs(elapsed)
      onInspectorUpdate?.({ kind: 'audio', status: 'failed', busy: false, elapsedMs: elapsed })
    } finally {
      setAudioBusy(false)
      audioAbortRef.current = null
    }
  }

  const imageProviderPayload = renderProviderErrorDetails(imageError)
  const audioProviderPayload = renderProviderErrorDetails(audioError)

  return (
    <div className="g-stack">
      {!supportsMediaEngine && (
        <div className="g-notice-inline is-warn">
          <span className="g-notice-lead">
            <span>
              <strong>{selectedProfile?.name}</strong> does not currently target an{' '}
              <code>openai</code> or <code>openai_compatible</code> account. Image generation and
              transcription require an OpenAI-compatible target.
            </span>
          </span>
        </div>
      )}

      <Card
        title="Media studio"
        description={
          mediaTab === 'image'
            ? 'Calls POST /v1/images/generations using the selected OpenAI-compatible profile.'
            : 'Calls POST /v1/audio/transcriptions using multipart upload to the selected OpenAI-compatible profile.'
        }
        action={
          <SegmentedControl<MediaTab>
            ariaLabel="Media tool"
            value={mediaTab}
            onChange={setMediaTab}
            options={[
              { value: 'image', label: 'Image generation', icon: <ImageIcon size={13} /> },
              { value: 'audio', label: 'Audio transcription', icon: <AudioLines size={13} /> },
            ]}
          />
        }
      >
        {mediaTab === 'image' ? (
          <div className="g-stack">
            <form className="g-stack" onSubmit={(e) => void handleGenerateImage(e)}>
              <Field label="Image prompt" htmlFor="media-image-prompt" required>
                <textarea
                  id="media-image-prompt"
                  className="g-textarea"
                  rows={3}
                  value={imagePrompt}
                  onChange={(e) => setImagePrompt(e.target.value)}
                  onKeyDown={(e) => {
                    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                      e.preventDefault()
                      if (canGenerateImage) void handleGenerateImage()
                    }
                  }}
                  placeholder="Describe the image you want to generate…"
                />
              </Field>

              <div className="g-two-col">
                <Field label="Size" htmlFor="media-image-size">
                  <Select
                    id="media-image-size"
                    label="Size"
                    value={imageSize}
                    onChange={setImageSize}
                    options={IMAGE_SIZES}
                  />
                </Field>

                <Field label="Count" htmlFor="media-image-count">
                  <Select
                    id="media-image-count"
                    label="Count"
                    value={imageCount}
                    onChange={setImageCount}
                    options={IMAGE_COUNTS}
                  />
                </Field>

                <Field label="Response format" htmlFor="media-image-format">
                  <Select
                    id="media-image-format"
                    label="Response format"
                    value={imageFormat}
                    onChange={setImageFormat}
                    options={IMAGE_FORMATS}
                  />
                </Field>

                <Field label="Quality" htmlFor="media-image-quality">
                  <Select
                    id="media-image-quality"
                    label="Quality"
                    value={imageQuality}
                    onChange={setImageQuality}
                    options={IMAGE_QUALITY}
                  />
                </Field>
              </div>

              <div className="g-row-between">
                <span className="g-field-hint">
                  Uses profile <strong>{profile || '—'}</strong> · ⌘↵ to generate
                </span>
                <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                  {imageBusy && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => imageAbortRef.current?.abort()}
                    >
                      Cancel
                    </Button>
                  )}
                  <Button
                    type="submit"
                    variant="primary"
                    icon={imageBusy ? <LoaderCircle size={14} className="g-spin" /> : <Sparkles size={14} />}
                    disabled={!canGenerateImage}
                    loading={imageBusy}
                  >
                    Generate image
                  </Button>
                </div>
              </div>
            </form>

            {Boolean(imageError) && (
              <div className="g-stack-sm">
                <ErrorCard
                  title="Image generation failed"
                  error={imageError}
                  onRetry={() => void handleGenerateImage()}
                />
                {imageProviderPayload && (
                  <details className="g-trace-details">
                    <summary>Provider error payload</summary>
                    <div className="g-trace-details-body">
                      <CodeBlock
                        label="Provider error JSON"
                        code={JSON.stringify(imageProviderPayload, null, 2)}
                      />
                    </div>
                  </details>
                )}
              </div>
            )}

            {generatedImages.length > 0 ? (
              <div className="g-stack-sm">
                <div className="g-row-between">
                  <span className="g-detail-label">
                    Generated output ({generatedImages.length})
                  </span>
                  {imageElapsedMs !== null && (
                    <Badge size="sm" variant="neutral">
                      {formatDuration(imageElapsedMs)}
                    </Badge>
                  )}
                </div>

                <div className="g-media-gallery">
                  {generatedImages.map((item) => (
                    <div key={item.index} className="g-media-card">
                      <div className="g-media-preview-wrap">
                        <img
                          src={item.src}
                          alt={item.revisedPrompt || imagePrompt || `Generated image ${item.index + 1}`}
                          className="g-media-preview-img"
                        />
                      </div>
                      {item.revisedPrompt && (
                        <p className="g-field-hint" style={{ margin: 0 }}>
                          Revised prompt: {item.revisedPrompt}
                        </p>
                      )}
                      <div className="g-row-between">
                        <Badge size="sm" variant="neutral">
                          {item.url ? 'URL' : 'Base64 PNG'}
                        </Badge>
                        <div className="g-row-wrap" style={{ gap: 'var(--space-1)' }}>
                          <Button
                            size="sm"
                            variant="ghost"
                            icon={<Copy size={13} />}
                            onClick={() => {
                              void navigator.clipboard.writeText(item.url || item.src).then(
                                () => toast.success(item.url ? 'Image URL copied' : 'Data URL copied'),
                                () => toast.error('Could not copy to clipboard'),
                              )
                            }}
                          >
                            Copy
                          </Button>
                          <Button
                            size="sm"
                            variant="secondary"
                            icon={<Download size={13} />}
                            onClick={() =>
                              downloadDataOrUrl(item.src, `generated-${item.index + 1}.png`)
                            }
                          >
                            Download
                          </Button>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ) : !imageBusy && !imageError ? (
              <EmptyState
                icon={<ImageIcon size={20} />}
                title="No images generated yet"
                description="Enter a prompt and choose a profile backed by OpenAI or an OpenAI-compatible provider."
              />
            ) : null}
          </div>
        ) : (
          <div className="g-stack">
            <form className="g-stack" onSubmit={(e) => void handleTranscribe(e)}>
              <div
                className={`g-media-dropzone${audioDragOver ? ' is-drag-over' : ''}`}
                onDragOver={(e) => {
                  e.preventDefault()
                  setAudioDragOver(true)
                }}
                onDragLeave={(e) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node)) {
                    setAudioDragOver(false)
                  }
                }}
                onDrop={(e) => {
                  e.preventDefault()
                  setAudioDragOver(false)
                  handleSelectAudioFile(e.dataTransfer.files)
                }}
              >
                <input
                  ref={audioInputRef}
                  type="file"
                  accept="audio/*,.mp3,.mp4,.mpeg,.mpga,.m4a,.wav,.webm,.ogg,.flac"
                  aria-label="Audio file"
                  className="g-file-input-hidden"
                  onChange={(e) => {
                    handleSelectAudioFile(e.target.files)
                    e.currentTarget.value = ''
                  }}
                />
                {audioFile ? (
                  <div className="g-stack-sm" style={{ width: '100%' }}>
                    <div className="g-row-between">
                      <span className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                        <AudioLines size={15} aria-hidden="true" />
                        <strong className="g-text-sm">{audioFile.name}</strong>
                        <Badge size="sm" variant="neutral">
                          {Math.max(1, Math.round(audioFile.size / 1024)).toLocaleString()} KB
                        </Badge>
                      </span>
                      <div className="g-row-wrap" style={{ gap: 'var(--space-1)' }}>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          onClick={() => audioInputRef.current?.click()}
                        >
                          Replace
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          icon={<X size={13} />}
                          aria-label="Clear audio file"
                          onClick={() => setAudioFile(null)}
                        >
                          Remove
                        </Button>
                      </div>
                    </div>
                    {audioPreviewUrl && (
                      <audio controls src={audioPreviewUrl} style={{ width: '100%' }} />
                    )}
                  </div>
                ) : (
                  <div className="g-row-between" style={{ width: '100%' }}>
                    <span className="g-field-hint">
                      Drop an audio file here (.mp3, .wav, .m4a, .webm, .ogg, up to 25 MB)
                    </span>
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      icon={<Upload size={13} />}
                      onClick={() => audioInputRef.current?.click()}
                    >
                      Choose audio file
                    </Button>
                  </div>
                )}
              </div>

              <div className="g-two-col">
                <Field
                  label="Language"
                  htmlFor="media-audio-language"
                  hint="Optional ISO-639-1 code (e.g. en, es, ja)."
                >
                  <TextInput
                    id="media-audio-language"
                    value={audioLanguage}
                    onChange={(e) => setAudioLanguage(e.target.value)}
                    placeholder="Auto-detect"
                  />
                </Field>

                <Field label="Response format" htmlFor="media-audio-format">
                  <Select
                    id="media-audio-format"
                    label="Response format"
                    value={audioFormat}
                    onChange={setAudioFormat}
                    options={AUDIO_FORMATS}
                  />
                </Field>
              </div>

              <Field
                label="Prompt hint"
                htmlFor="media-audio-prompt"
                hint="Optional vocabulary, names, or punctuation guidance."
              >
                <TextInput
                  id="media-audio-prompt"
                  value={audioPrompt}
                  onChange={(e) => setAudioPrompt(e.target.value)}
                  placeholder="Optional terminology or style hint"
                />
              </Field>

              <div className="g-row-between">
                <span className="g-field-hint">
                  Uses profile <strong>{profile || '—'}</strong> · multipart POST /v1/audio/transcriptions
                </span>
                <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                  {audioBusy && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => audioAbortRef.current?.abort()}
                    >
                      Cancel
                    </Button>
                  )}
                  <Button
                    type="submit"
                    variant="primary"
                    icon={audioBusy ? <LoaderCircle size={14} className="g-spin" /> : <AudioLines size={14} />}
                    disabled={!canTranscribeAudio}
                    loading={audioBusy}
                  >
                    Transcribe audio
                  </Button>
                </div>
              </div>
            </form>

            {Boolean(audioError) && (
              <div className="g-stack-sm">
                <ErrorCard
                  title="Transcription failed"
                  error={audioError}
                  onRetry={() => void handleTranscribe()}
                />
                {audioProviderPayload && (
                  <details className="g-trace-details">
                    <summary>Provider error payload</summary>
                    <div className="g-trace-details-body">
                      <CodeBlock
                        label="Provider error JSON"
                        code={JSON.stringify(audioProviderPayload, null, 2)}
                      />
                    </div>
                  </details>
                )}
              </div>
            )}

            {transcriptText ? (
              <div className="g-stack-sm">
                <div className="g-row-between">
                  <div className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                    <span className="g-detail-label">Transcript</span>
                    {transcriptMeta?.language && (
                      <Badge size="sm" variant="neutral">
                        {transcriptMeta.language}
                      </Badge>
                    )}
                    {typeof transcriptMeta?.duration === 'number' && (
                      <Badge size="sm" variant="neutral">
                        {transcriptMeta.duration.toFixed(1)}s
                      </Badge>
                    )}
                    {audioElapsedMs !== null && (
                      <StatusPill status="succeeded" label={formatDuration(audioElapsedMs)} />
                    )}
                  </div>
                  <div className="g-row-wrap" style={{ gap: 'var(--space-1)' }}>
                    <Button
                      size="sm"
                      variant="ghost"
                      icon={copiedTranscript ? <Check size={13} /> : <Copy size={13} />}
                      onClick={() => {
                        void navigator.clipboard.writeText(transcriptText).then(
                          () => {
                            setCopiedTranscript(true)
                            toast.success('Transcript copied')
                          },
                          () => toast.error('Could not copy transcript'),
                        )
                      }}
                    >
                      {copiedTranscript ? 'Copied' : 'Copy transcript'}
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      icon={<Download size={13} />}
                      onClick={() => {
                        const ext =
                          audioFormat === 'srt' || audioFormat === 'vtt'
                            ? audioFormat
                            : audioFormat === 'verbose_json' && transcriptMeta?.rawJson
                              ? 'json'
                              : 'txt'
                        downloadText(
                          ext === 'json' && transcriptMeta?.rawJson
                            ? transcriptMeta.rawJson
                            : transcriptText,
                          `transcript.${ext}`,
                        )
                      }}
                    >
                      Download
                    </Button>
                  </div>
                </div>

                <pre className="g-trace-block" style={{ margin: 0, whiteSpace: 'pre-wrap' }}>
                  {transcriptText}
                </pre>

                {transcriptMeta?.segments && transcriptMeta.segments.length > 0 && (
                  <details className="g-trace-details" open>
                    <summary>Segments ({transcriptMeta.segments.length})</summary>
                    <div className="g-trace-details-body">
                      <ul className="g-media-segments">
                        {transcriptMeta.segments.map((seg, idx) => (
                          <li key={seg.id ?? idx} className="g-media-segment-row">
                            <span className="g-mono g-hint-sm">
                              {formatAudioSeconds(seg.start)}–{formatAudioSeconds(seg.end)}
                            </span>
                            <span>{seg.text ?? ''}</span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  </details>
                )}
              </div>
            ) : !audioBusy && !audioError ? (
              <EmptyState
                icon={<AudioLines size={20} />}
                title="No transcript yet"
                description="Choose an audio file and profile targeting an OpenAI-compatible speech endpoint."
              />
            ) : null}
          </div>
        )}
      </Card>

      {history.length > 0 && (
        <Card
          title="Recent media outputs"
          description="Captured in this browser session. Use Activity → Requests (Image / Audio) for gateway request history."
          action={
            <Button size="sm" variant="ghost" onClick={() => setHistory([])}>
              Clear session list
            </Button>
          }
        >
          <div className="g-stack-sm">
            {history.map((entry) => (
              <div key={entry.id} className="g-media-history-item">
                <div className="g-row-between">
                  <span className="g-row-wrap" style={{ gap: 'var(--space-2)' }}>
                    <Badge size="sm" variant="info">
                      {entry.kind}
                    </Badge>
                    <span className="g-text-sm" style={{ fontWeight: 500 }}>
                      {entry.profile}
                    </span>
                    <span className="g-field-hint">{entry.summary}</span>
                  </span>
                  <Badge size="sm" variant="neutral">
                    {formatDuration(entry.durationMs)}
                  </Badge>
                </div>
                {entry.images && entry.images.length > 0 && (
                  <div className="g-media-thumb-strip">
                    {entry.images.map((img, i) => (
                      <img
                        key={i}
                        src={img.src}
                        alt={img.revisedPrompt || entry.summary}
                        className="g-media-thumb"
                      />
                    ))}
                  </div>
                )}
              </div>
            ))}
          </div>
        </Card>
      )}
    </div>
  )
}
