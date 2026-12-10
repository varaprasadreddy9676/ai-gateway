import { useEffect, useState } from 'react'
import type { Profile, TaskResult } from '../api'
import { useApi, PageHeader, Panel, Alert, Empty } from './common'

type EventLine = { type: string; data: string }
export function Playground() {
  const api = useApi()
  const [profiles, setProfiles] = useState<Profile[]>([])
  const [mode, setMode] = useState<'chat' | 'task'>('chat')
  const [key, setKey] = useState('')
  const [profile, setProfile] = useState('')
  const [prompt, setPrompt] = useState('')
  const [stream, setStream] = useState(true)
  const [output, setOutput] = useState('')
  const [events, setEvents] = useState<EventLine[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { api.profiles().then(data => { setProfiles(data); if (data[0]) setProfile(data[0].name) }).catch(e => setError(e.message)) }, [api])
  async function runChat() {
    setBusy(true); setError(''); setOutput(''); const controller = new AbortController()
    try {
      const response = await api.chat(key, { model: profile, messages: [{ role: 'user', content: prompt }], stream }, controller.signal)
      if (!response.ok) throw new Error(await responseError(response))
      if (!stream) { const data = await response.json(); setOutput(data.choices?.[0]?.message?.content ?? JSON.stringify(data, null, 2)); return }
      const reader = response.body?.getReader(); if (!reader) throw new Error('Streaming response is unavailable.')
      const decoder = new TextDecoder(); let buffer = ''
      while (true) { const { done, value } = await reader.read(); if (done) break; buffer += decoder.decode(value, { stream: true }); const chunks = buffer.split('\n\n'); buffer = chunks.pop() ?? ''; for (const chunk of chunks) for (const line of chunk.split('\n')) { if (!line.startsWith('data: ')) continue; const payload = line.slice(6); if (payload === '[DONE]') continue; try { const item = JSON.parse(payload); const text = item.choices?.[0]?.delta?.content; if (text) setOutput(prev => prev + text) } catch { /* ignore non-json stream frames */ } } }
    } catch (e) { if ((e as Error).name !== 'AbortError') setError((e as Error).message) } finally { setBusy(false) }
  }
  async function runTask() {
    setBusy(true); setError(''); setOutput(''); setEvents([]); const controller = new AbortController()
    try {
      const response = await api.task(key, profile, prompt, controller.signal)
      if (!response.ok) throw new Error(await responseError(response))
      let task = await response.json() as TaskResult
      setEvents([{ type: 'submitted', data: JSON.stringify(task) }])
      const eventController = new AbortController()
      void readEvents(task.id, eventController).catch(() => undefined)
      const started = Date.now()
      while (task.status === 'queued' || task.status === 'running') {
        if (Date.now() - started > 60000) { eventController.abort(); setOutput('Task is still running after 60 seconds. Task ID: ' + task.id); return }
        await new Promise(resolve => window.setTimeout(resolve, 1200))
        const check = await api.getTask(key, task.id, controller.signal)
        if (!check.ok) throw new Error(await responseError(check))
        task = await check.json() as TaskResult
      }
      eventController.abort()
      setEvents(prev => [...prev, { type: task.status, data: JSON.stringify(task) }])
      setOutput(JSON.stringify(task.result ?? task.error ?? task, null, 2))
    } catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  async function readEvents(id: string, controller: AbortController) {
    const response = await api.taskEvents(key, id, controller.signal)
    if (!response.ok || !response.body) return
    const reader = response.body.getReader(); const decoder = new TextDecoder(); let buffer = ''
    try { while (!controller.signal.aborted) { const { done, value } = await reader.read(); if (done) break; buffer += decoder.decode(value, { stream: true }); const pieces = buffer.split('\n\n'); buffer = pieces.pop() ?? ''; for (const piece of pieces) { const type = piece.split('\n').find(line => line.startsWith('event: '))?.slice(7) ?? 'event'; const data = piece.split('\n').find(line => line.startsWith('data: '))?.slice(6) ?? ''; setEvents(prev => [...prev.slice(-29), { type, data }]) } } } catch { /* aborted at terminal state */ } finally { reader.cancel().catch(() => undefined) }
  }
  return <div className="page-wrap"><PageHeader kicker="DEVELOPMENT / PLAYGROUND" title="Playground" description="Send a request through an application key and inspect the response."/>
    {error && <Alert>{error}</Alert>}
    <div className="playground-grid"><Panel title="Request setup"><div className="mode-tabs" role="tablist"><button className={mode === 'chat' ? 'selected' : ''} onClick={() => setMode('chat')}>Chat completion</button><button className={mode === 'task' ? 'selected' : ''} onClick={() => setMode('task')}>Task mode</button></div>
      <div className="play-form"><label>Application key<input type="password" autoComplete="off" value={key} onChange={e => setKey(e.target.value)} placeholder="gwk_…"/></label><label>Profile<select value={profile} onChange={e => setProfile(e.target.value)}>{profiles.map(p => <option key={p.id} value={p.name}>{p.name}</option>)}</select></label><label>Prompt<textarea rows={9} value={prompt} onChange={e => setPrompt(e.target.value)} placeholder="Write a prompt for the selected profile…"/></label>
        {mode === 'chat' && <label className="check-line"><input type="checkbox" checked={stream} onChange={e => setStream(e.target.checked)}/> Stream response</label>}
        {mode === 'task' && <p className="help">Submits with wait=60 and follows task events until a terminal state.</p>}
        <button className="primary run-button" disabled={busy || !key || !profile || !prompt.trim()} onClick={() => mode === 'chat' ? void runChat() : void runTask()}>{busy ? <><span className="spinner"/> Running…</> : mode === 'chat' ? '▶ Run completion' : '▶ Submit task'}</button>
      </div>
    </Panel><div className="stack"><Panel title="Response" meta={busy ? <span className="live-label"><i/>RUNNING</span> : undefined}>{output ? <pre className="output-block">{output}</pre> : <Empty title="Ready for a request" detail="The response will appear here."/>}</Panel>{mode === 'task' && <Panel title="Task events" meta={<span className="count-label">{events.length} EVENTS</span>}>{events.length ? <div className="event-list">{events.map((event, i) => <div className="event-row" key={`${event.type}-${i}`}><span className="event-bullet"/><div><strong>{event.type}</strong><code>{event.data}</code></div></div>)}</div> : <Empty title="No task events" detail="Submitted task events will be shown here."/>}</Panel>}</div></div>
  </div>
}
async function responseError(response: Response) { try { const body = await response.json(); return body.error?.message ?? `${response.status} ${response.statusText}` } catch { return `${response.status} ${response.statusText}` } }
