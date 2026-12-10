import { useEffect, useMemo, useState } from 'react'
import type { Account, Application, RequestRow, Usage as UsageSummary } from '../api'
import { useApi, PageHeader, Panel, Empty, Alert, StatePill } from './common'
import { formatDuration } from './Overview'

type Filters = { application: string; account: string; engine: string; from: string; to: string }
const init: Filters = { application: '', account: '', engine: '', from: '', to: '' }
function queryOf(f: Filters) { const p = new URLSearchParams(); Object.entries(f).forEach(([key, value]) => { if (value) p.set(key, key === 'from' || key === 'to' ? new Date(value).toISOString() : value) }); const query = p.toString(); return query ? `?${query}` : '' }
export function Usage() {
  const api = useApi()
  const [filters, setFilters] = useState(init)
  const [summary, setSummary] = useState<UsageSummary>()
  const [rows, setRows] = useState<RequestRow[]>([])
  const [apps, setApps] = useState<Application[]>([])
  const [accounts, setAccounts] = useState<Account[]>([])
  const [error, setError] = useState('')
  const query = useMemo(() => queryOf(filters), [filters])
  useEffect(() => { api.applications().then(setApps).catch(e => setError(e.message)); api.accounts().then(setAccounts).catch(e => setError(e.message)) }, [api])
  useEffect(() => { setError(''); Promise.all([api.usage(query), api.requests(`${query}${query ? '&' : '?'}limit=100`)]).then(([usage, requests]) => { setSummary(usage); setRows(requests.data) }).catch(e => setError(e.message)) }, [api, query])
  const set = (key: keyof Filters, value: string) => setFilters(prev => ({ ...prev, [key]: value }))
  return <div className="page-wrap"><PageHeader kicker="OBSERVABILITY / USAGE" title="Usage" description="Review request outcomes, latency, and token totals across the gateway." action={<button className="secondary" onClick={() => setFilters(init)}>Reset filters</button>}/>
    {error && <Alert>{error}</Alert>}
    <Panel title="Filters"><div className="filters-grid"><label>Application<select value={filters.application} onChange={e => set('application', e.target.value)}><option value="">All applications</option>{apps.map(a => <option key={a.id} value={a.id}>{a.name}</option>)}</select></label><label>Account<select value={filters.account} onChange={e => set('account', e.target.value)}><option value="">All accounts</option>{accounts.map(a => <option key={a.id} value={a.id}>{a.name}</option>)}</select></label><label>Engine<select value={filters.engine} onChange={e => set('engine', e.target.value)}><option value="">All engines</option><option value="codex">Codex</option><option value="claude_code">Claude Code</option><option value="agy">Antigravity</option></select></label><label>From<input type="datetime-local" value={filters.from} onChange={e => set('from', e.target.value)}/></label><label>To<input type="datetime-local" value={filters.to} onChange={e => set('to', e.target.value)}/></label></div></Panel>
    <div className="metric-grid usage-metrics"><SmallMetric label="REQUESTS" value={summary?.requests}/><SmallMetric label="FAILURES" value={summary?.failures}/><SmallMetric label="INPUT TOKENS" value={summary?.input_tokens?.toLocaleString()}/><SmallMetric label="OUTPUT TOKENS" value={summary?.output_tokens?.toLocaleString()}/><SmallMetric label="TOTAL DURATION" value={summary ? formatDuration(summary.duration_ms) : undefined}/></div>
    <Panel title="Request log" meta={<span className="count-label">LATEST 100</span>}>{rows.length ? <div className="table-scroll"><table><thead><tr><th>TIME</th><th>PROFILE</th><th>APPLICATION</th><th>ENGINE / MODEL</th><th>ACCOUNT</th><th>STATUS</th><th>DURATION</th><th>TOKENS</th></tr></thead><tbody>{rows.map(r => <tr key={r.id}><td>{new Date(r.started_at).toLocaleString()}</td><td><strong>{r.profile}</strong><small className="cell-sub">{r.kind}</small></td><td className="mono">{r.application_id?.slice(0, 10) ?? '—'}</td><td>{r.engine ?? '—'}<small className="cell-sub">{r.model ?? ''}</small></td><td className="mono">{r.account_id?.slice(0, 10) ?? '—'}</td><td><StatePill value={r.status}/>{r.error !== undefined && r.error !== null && <small className="cell-sub">{typeof r.error === 'string' ? r.error : JSON.stringify(r.error)}</small>}</td><td>{formatDuration(r.duration_ms)}</td><td>{(r.input_tokens ?? 0) + (r.output_tokens ?? 0) || '—'}</td></tr>)}</tbody></table></div> : <Empty title="No matching requests" detail="Try changing the filters or check back after traffic arrives."/>}</Panel>
  </div>
}
function SmallMetric({ label, value }: { label: string; value?: number | string }) { return <div className="metric-card compact"><div className="metric-label">{label}</div><div className="metric-value">{value ?? '—'}</div></div> }
