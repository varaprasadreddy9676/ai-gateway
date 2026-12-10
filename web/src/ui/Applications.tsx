import { useCallback, useEffect, useState } from 'react'
import type { Account, Application } from '../api'
import { useApi, PageHeader, Panel, Empty, Alert, StatePill } from './common'

type VisibleKey = { id: string; prefix: string; key?: string }
export function Applications() {
  const api = useApi()
  const [apps, setApps] = useState<Application[]>([])
  const [accounts, setAccounts] = useState<Account[]>([])
  const [selected, setSelected] = useState('')
  const [allowed, setAllowed] = useState<string[]>([])
  const [keys, setKeys] = useState<Record<string, VisibleKey[]>>({})
  const [name, setName] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const current = apps.find(a => a.id === selected)
  const loadApps = useCallback(() => api.applications().then(data => { setApps(data); if (!selected && data[0]) setSelected(data[0].id) }).catch(e => setError(e.message)), [api, selected])
  useEffect(() => { void loadApps(); api.accounts().then(setAccounts).catch(e => setError(e.message)) }, [api, loadApps])
  useEffect(() => { if (selected) { api.applicationAccounts(selected).then(setAllowed).catch(e => setError(e.message)); api.applicationKeys(selected).then(data => setKeys(prev => { const merged = new Map(data.map(key => [key.id, key])); for (const key of prev[selected] ?? []) if (key.key) merged.set(key.id, { ...merged.get(key.id), ...key }); return { ...prev, [selected]: [...merged.values()] } })).catch(e => setError(e.message)) } }, [api, selected])
  async function createApp(e: React.FormEvent) { e.preventDefault(); setError(''); try { const app = await api.createApplication({ name }); setName(''); setApps(prev => [...prev, app]); setSelected(app.id); setNotice('Application created.') } catch (err) { setError((err as Error).message) } }
  async function saveAllowed() { if (!current) return; setBusy(true); setError(''); try { await api.allowAccounts(current.id, allowed); setNotice('Allowed accounts saved.') } catch (e) { setError((e as Error).message) } finally { setBusy(false) } }
  async function createKey() { if (!current) return; setError(''); try { const key = await api.createKey(current.id); setKeys(prev => ({ ...prev, [current.id]: [{ id: key.id, prefix: key.prefix, key: key.key }, ...(prev[current.id] ?? [])] })); setNotice('Copy this key now. The full value is only returned once.') } catch (e) { setError((e as Error).message) } }
  async function revoke(key: VisibleKey) { if (!window.confirm('Revoke this application key?')) return; try { await api.revokeKey(key.id); setKeys(prev => ({ ...prev, [selected]: (prev[selected] ?? []).filter(k => k.id !== key.id) })) } catch (e) { setError((e as Error).message) } }
  async function copy(value: string) { await navigator.clipboard.writeText(value); setNotice('Copied to clipboard.') }
  const base = window.location.origin
  return <div className="page-wrap"><PageHeader kicker="ACCESS / APPLICATIONS" title="Applications" description="Issue client credentials and constrain which accounts an application can use."/>
    {error && <Alert>{error}</Alert>}{notice && <Alert tone="info">{notice}</Alert>}
    <div className="content-grid app-grid"><Panel title="Application registry" meta={<span className="count-label">{apps.length} TOTAL</span>}>
      <form className="inline-create" onSubmit={createApp}><input aria-label="New application name" placeholder="New application name" required value={name} onChange={e => setName(e.target.value)}/><button className="primary">Create</button></form>
      {apps.length ? <div className="app-list">{apps.map(app => <button key={app.id} className={`app-row${selected === app.id ? ' selected' : ''}`} onClick={() => { setSelected(app.id); setNotice('') }}><span className="app-avatar">{app.name.slice(0, 1).toUpperCase()}</span><span className="grow"><strong>{app.name}</strong><small>{app.id}</small></span><StatePill value={app.disabled ? 'disabled' : 'enabled'}/></button>)}</div> : <Empty title="No applications" detail="Create one to issue an API key."/>}
    </Panel>
    {current && <div className="stack"><Panel title="Allowed accounts" meta={<span className="count-label">{allowed.length} SELECTED</span>}>
      <p className="panel-copy">Requests from <strong>{current.name}</strong> can only run on these accounts.</p>
      <div className="picker-list">{accounts.map(a => <label className="picker-row" key={a.id}><input type="checkbox" checked={allowed.includes(a.id)} onChange={e => setAllowed(prev => e.target.checked ? [...prev, a.id] : prev.filter(id => id !== a.id))}/><span className="grow"><strong>{a.name}</strong><small>{a.engine} · {a.auth_method}</small></span><StatePill value={a.health}/></label>)}</div>
      {!accounts.length && <Empty title="No accounts available" detail="Add accounts before assigning access."/>}<button className="secondary save-allow" disabled={busy} onClick={saveAllowed}>{busy ? 'Saving…' : 'Save account access'}</button>
    </Panel><Panel title="Application keys" meta={<button className="text-button" onClick={createKey}>＋ Create key</button>}>
      <p className="panel-copy">Full keys are shown once at creation. Store them securely in your client application.</p>
      {(keys[selected] ?? []).length ? (keys[selected] ?? []).map(k => <div className="key-row" key={k.id}><div className="grow"><code>{k.key ?? `${k.prefix}••••••••`}</code>{k.key && <small>Full key visible once</small>}</div>{k.key && <button className="secondary small-button" onClick={() => copy(k.key!)}>Copy</button>}<button className="text-button danger-text" onClick={() => revoke(k)}>Revoke</button></div>) : <Empty title="No visible keys" detail="Create a key to connect a client."/>}
    </Panel></div>}</div>
    {current && <Panel title="Integration snippet" meta={<span className="count-label">OPENAI COMPATIBLE</span>}><div className="snippet-grid"><Snippet title="cURL" text={`curl ${base}/v1/chat/completions \\\n  -H "Authorization: Bearer $GW_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"your-profile","messages":[{"role":"user","content":"Hello"}]}'`}/><Snippet title="OpenAI Python SDK" text={`from openai import OpenAI\n\nclient = OpenAI(\n    api_key="${'${GW_API_KEY}' }",\n    base_url="${base}/v1",\n)\nresponse = client.chat.completions.create(\n    model="your-profile",\n    messages=[{"role": "user", "content": "Hello"}],\n)`}/></div></Panel>}
  </div>
}
function Snippet({ title, text }: { title: string; text: string }) { return <div className="snippet"><div className="snippet-head"><strong>{title}</strong><button className="text-button" onClick={() => navigator.clipboard.writeText(text)}>Copy</button></div><pre>{text}</pre></div> }
