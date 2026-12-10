import { useCallback, useEffect, useState } from 'react'
import type { Account, Profile, Target } from '../api'
import { useApi, PageHeader, Panel, Empty, Alert, StatePill } from './common'
import { Field } from './Accounts'
import { moveTarget, removeTarget } from '../target-editor'

const emptyTarget: Target = { engine: 'codex', model: '' }
const fresh = () => ({ name: '', kind: 'agent', capability: '', timeout_s: 600, defaults: '{}', targets: [{ ...emptyTarget }] })
export function Profiles() {
  const api = useApi()
  const [rows, setRows] = useState<Profile[]>([])
  const [accounts, setAccounts] = useState<Account[]>([])
  const [editing, setEditing] = useState<Profile | null | false>(false)
  const [form, setForm] = useState(fresh())
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const load = useCallback(() => api.profiles().then(setRows).catch(e => setError(e.message)), [api])
  useEffect(() => { void load(); api.accounts().then(setAccounts).catch(e => setError(e.message)) }, [api, load])
  function open(profile?: Profile) { setEditing(profile ?? null); setForm(profile ? { name: profile.name, kind: profile.kind, capability: profile.capability ?? '', timeout_s: profile.timeout_s, defaults: typeof profile.defaults === 'string' ? profile.defaults : JSON.stringify(profile.defaults ?? {}, null, 2), targets: profile.targets.map(t => ({ ...t })) } : fresh()); setError('') }
  function updateTarget(index: number, changes: Partial<Target>) { setForm(prev => ({ ...prev, targets: prev.targets.map((target, i) => i === index ? { ...target, ...changes } : target) })) }
  async function save(e: React.FormEvent) { e.preventDefault(); setError(''); let defaults: unknown; try { defaults = JSON.parse(form.defaults) } catch { setError('Defaults must be valid JSON.'); return } setBusy(true); try { const payload = { ...form, capability: form.capability || undefined, timeout_s: Number(form.timeout_s), defaults, targets: form.targets.map(t => ({ engine: t.engine, model: t.model, ...(t.account_id ? { account_id: t.account_id } : {}) })) }; if (editing) await api.updateProfile(editing.id, payload); else await api.createProfile(payload); setEditing(false); await load() } catch (err) { setError((err as Error).message) } finally { setBusy(false) } }
  async function remove(profile: Profile) { if (!window.confirm(`Delete profile “${profile.name}”?`)) return; try { await api.deleteProfile(profile.id); await load() } catch (e) { setError((e as Error).message) } }
  return <div className="page-wrap"><PageHeader kicker="ROUTING / PROFILES" title="Profiles" description="Define ordered engine targets and request defaults for client applications." action={<button className="primary" onClick={() => open()}>＋ New profile</button>}/>
    {error && <Alert>{error}</Alert>}
    {editing !== false && <Panel title={editing ? 'Edit profile' : 'New profile'} className="form-panel"><form className="form-grid" onSubmit={save}>
      <Field label="Profile name"><input required value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder="chat-fast"/></Field>
      <Field label="Kind"><select value={form.kind} onChange={e => setForm({ ...form, kind: e.target.value })}><option value="agent">Agent</option><option value="model">Model</option></select></Field>
      <Field label="Capability (optional)"><input value={form.capability} onChange={e => setForm({ ...form, capability: e.target.value })} placeholder="chat"/></Field>
      <Field label="Timeout (seconds)"><input type="number" min="1" value={form.timeout_s} onChange={e => setForm({ ...form, timeout_s: Number(e.target.value) })}/></Field>
      <div className="wide target-editor"><div className="subhead"><div><strong>Ordered targets</strong><small>Fallback proceeds from the first target downward.</small></div><button type="button" className="secondary small-button" onClick={() => setForm(prev => ({ ...prev, targets: [...prev.targets, { ...emptyTarget }] }))}>＋ Add target</button></div>
        {form.targets.map((target, index) => <div className="target-row" key={index}><span className="target-order">{String(index + 1).padStart(2, '0')}</span><select aria-label={`Target ${index + 1} engine`} value={target.engine} onChange={e => updateTarget(index, { engine: e.target.value })}><option value="codex">Codex</option><option value="claude_code">Claude Code</option><option value="agy">Antigravity</option></select><input aria-label={`Target ${index + 1} model`} required placeholder="Model / capability" value={target.model} onChange={e => updateTarget(index, { model: e.target.value })}/><select aria-label={`Target ${index + 1} account`} value={target.account_id ?? ''} onChange={e => updateTarget(index, { account_id: e.target.value || undefined })}><option value="">Any allowed account</option>{accounts.filter(a => a.engine === target.engine).map(a => <option value={a.id} key={a.id}>{a.name}</option>)}</select><div className="target-controls"><button type="button" aria-label="Move target up" disabled={index === 0} onClick={() => setForm(prev => ({ ...prev, targets: moveTarget(prev.targets, index, -1) }))}>↑</button><button type="button" aria-label="Move target down" disabled={index === form.targets.length - 1} onClick={() => setForm(prev => ({ ...prev, targets: moveTarget(prev.targets, index, 1) }))}>↓</button><button type="button" aria-label="Remove target" disabled={form.targets.length < 2} onClick={() => setForm(prev => ({ ...prev, targets: removeTarget(prev.targets, index) }))}>×</button></div></div>)}
      </div>
      <Field label="Defaults JSON" wide><textarea rows={5} spellCheck={false} value={form.defaults} onChange={e => setForm({ ...form, defaults: e.target.value })}/></Field>
      <div className="form-actions"><button type="button" className="secondary" onClick={() => setEditing(false)}>Cancel</button><button className="primary" disabled={busy}>{busy ? 'Saving…' : 'Save profile'}</button></div>
    </form></Panel>}
    <Panel title="Routing profiles" meta={<span className="count-label">{rows.length} TOTAL</span>}>
      {rows.length ? <div className="profile-grid">{rows.map(profile => <article className="profile-card" key={profile.id}><div className="profile-top"><span className="profile-icon">⌁</span><StatePill value={profile.kind}/><div className="grow"/><button className="text-button" onClick={() => open(profile)}>Edit</button><button className="text-button danger-text" onClick={() => remove(profile)}>Delete</button></div><h3>{profile.name}</h3><p className="muted">{profile.capability || 'General purpose'} · {profile.timeout_s}s timeout</p><div className="route-line">{profile.targets.map((target, i) => <span key={`${target.engine}-${target.model}-${i}`}><b>{target.engine}</b><small>{target.model}</small>{target.account_id && <em>pinned</em>}{i < profile.targets.length - 1 && <i>→</i>}</span>)}</div><div className="defaults-preview"><small>DEFAULTS</small><code>{JSON.stringify(profile.defaults ?? {})}</code></div></article>)}</div> : <Empty title="No profiles configured" detail="Create a profile with one or more ordered targets."/>}
    </Panel>
  </div>
}
