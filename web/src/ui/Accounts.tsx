import { useCallback, useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Account } from '../api'
import { ApiError } from '../api'
import { useApi, PageHeader, Panel, StatePill, Empty, Alert } from './common'

const blank = { name: '', engine: 'codex', auth_method: 'subscription', enabled: true, max_concurrency: 1, config: '{}' }
export function Accounts() {
  const api = useApi()
  const [rows, setRows] = useState<Account[]>([])
  const [editing, setEditing] = useState<Account | null | false>(false)
  const [form, setForm] = useState(blank)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)
  const load = useCallback(() => api.accounts().then(setRows).catch(e => setError(e.message)), [api])
  useEffect(() => { void load() }, [load])
  function open(account?: Account) { setEditing(account ?? null); setForm(account ? { name: account.name, engine: account.engine, auth_method: account.auth_method, enabled: account.enabled, max_concurrency: account.max_concurrency, config: JSON.stringify(account.config ?? {}, null, 2) } : blank); setError(''); setNotice('') }
  async function save(event: FormEvent) { event.preventDefault(); setError(''); let config: Record<string, unknown>; try { config = JSON.parse(form.config) } catch { setError('Config must be valid JSON.'); return } setBusy(true); try { const body = { ...form, config, max_concurrency: Number(form.max_concurrency) }; if (editing) await api.updateAccount(editing.id, body); else await api.createAccount(body); setEditing(false); await load() } catch (e) { setError((e as Error).message) } finally { setBusy(false) } }
  async function remove(account: Account) { if (!window.confirm(`Delete account “${account.name}”?`)) return; try { await api.deleteAccount(account.id); await load() } catch (e) { setError((e as Error).message) } }
  async function action(account: Account, action: 'login' | 'test') { setNotice(''); setError(''); try { await api.testAccountAction(account.id, action); setNotice(`${action === 'login' ? 'Login' : 'Test'} request completed.`) } catch (e) { if (e instanceof ApiError && e.status === 404) setNotice('Not available yet — account login and test endpoints arrive in increment 2.'); else setError((e as Error).message) } }
  return <div className="page-wrap"><PageHeader kicker="RESOURCES / ACCOUNTS" title="Accounts" description="Manage execution identities and their routing capacity." action={<button className="primary" onClick={() => open()}>＋ Add account</button>}/>
    {error && <Alert>{error}</Alert>}{notice && <Alert tone="info">{notice}</Alert>}
    {editing !== false && <Panel title={editing ? 'Edit account' : 'New account'} className="form-panel"><form className="form-grid" onSubmit={save}>
      <Field label="Account name"><input required value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder="e.g. codex-primary"/></Field>
      <Field label="Engine"><select value={form.engine} onChange={e => setForm({ ...form, engine: e.target.value, auth_method: e.target.value === 'agy' ? 'subscription' : 'subscription' })}><option value="codex">Codex</option><option value="claude_code">Claude Code</option><option value="agy">Antigravity</option></select></Field>
      <Field label="Auth method"><select value={form.auth_method} onChange={e => setForm({ ...form, auth_method: e.target.value })}><option value="subscription">Subscription</option><option value="api_key">API key</option></select></Field>
      <Field label="Max concurrency"><input type="number" min="1" value={form.max_concurrency} onChange={e => setForm({ ...form, max_concurrency: Number(e.target.value) })}/></Field>
      <Field label="Config JSON" wide><textarea rows={4} spellCheck={false} value={form.config} onChange={e => setForm({ ...form, config: e.target.value })}/><small className="help">Authentication state and secrets should be configured through the gateway's supported flow.</small></Field>
      <label className="check-line"><input type="checkbox" checked={form.enabled} onChange={e => setForm({ ...form, enabled: e.target.checked })}/> Enabled for routing</label>
      <div className="form-actions"><button type="button" className="secondary" onClick={() => setEditing(false)}>Cancel</button><button className="primary" disabled={busy}>{busy ? 'Saving…' : 'Save account'}</button></div>
    </form></Panel>}
    <Panel title="Configured accounts" meta={<span className="count-label">{rows.length} TOTAL</span>}>
      {rows.length ? <div className="table-scroll"><table><thead><tr><th>ACCOUNT</th><th>ENGINE</th><th>AUTH</th><th>HEALTH</th><th>COOLDOWN</th><th>CONCURRENCY</th><th>STATE</th><th/></tr></thead><tbody>{rows.map(a => <tr key={a.id}><td><strong>{a.name}</strong><small className="cell-sub mono">{a.id.slice(0, 12)}</small></td><td><span className="engine-tag">{a.engine}</span></td><td>{a.auth_method}</td><td><StatePill value={a.health}/></td><td>{a.cooldown_until ? new Date(a.cooldown_until).toLocaleString() : '—'}</td><td>{a.max_concurrency}</td><td><StatePill value={a.enabled ? 'enabled' : 'disabled'}/></td><td><div className="row-actions"><button className="text-button" onClick={() => action(a, 'login')}>Connect</button><button className="text-button" onClick={() => action(a, 'test')}>Test</button><button className="text-button" onClick={() => open(a)}>Edit</button><button className="text-button danger-text" onClick={() => remove(a)}>Delete</button></div></td></tr>)}</tbody></table></div> : <Empty title="No accounts yet" detail="Create an account to make it available to profiles."/>}
    </Panel>
  </div>
}
export function Field({ label, children, wide = false }: { label: string; children: ReactNode; wide?: boolean }) { return <div className={`field${wide ? ' wide' : ''}`}><label>{label}</label>{children}</div> }
