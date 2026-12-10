import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import type { Account, Application, Profile, RequestRow, Usage } from '../api'
import { useApi, PageHeader, Panel, StatePill, Empty, Alert } from './common'

export function Overview() {
  const api = useApi()
  const [data, setData] = useState<{ accounts: Account[]; apps: Application[]; profiles: Profile[]; usage: Usage; requests: RequestRow[] }>()
  const [error, setError] = useState('')
  useEffect(() => { Promise.all([api.accounts(), api.applications(), api.profiles(), api.usage(), api.requests('?limit=8')]).then(([accounts, apps, profiles, usage, requests]) => setData({ accounts, apps, profiles, usage, requests: requests.data })).catch(e => setError(e.message)) }, [api])
  const failureRate = data?.usage.requests ? Math.round(data.usage.failures / data.usage.requests * 100) : 0
  return <div className="page-wrap"><PageHeader kicker="SYSTEM / OVERVIEW" title="Overview" description="A live read on gateway accounts, applications, profiles, and request health." action={<span className="live-label"><i/>CONNECTED</span>} />
    {error && <Alert>{error}</Alert>}
    <div className="metric-grid">
      <Metric label="TOTAL REQUESTS" value={data?.usage.requests} detail={`${failureRate}% failure rate`} accent="blue" />
      <Metric label="ACTIVE ACCOUNTS" value={data?.accounts.filter(a => a.enabled).length} detail={`${data?.accounts.length ?? '—'} configured`} accent="green" />
      <Metric label="APPLICATIONS" value={data?.apps.length} detail={`${data?.apps.filter(a => !a.disabled).length ?? '—'} enabled`} accent="amber" />
      <Metric label="PROFILES" value={data?.profiles.length} detail="routing configurations" accent="slate" />
    </div>
    <div className="content-grid overview-grid">
      <Panel title="Account health" meta={<Link className="text-link" to="/accounts">All accounts ↗</Link>}>
        {data?.accounts.length ? <div className="health-list">{data.accounts.map(a => <div className="health-row" key={a.id}><span className="engine-glyph">{a.engine.slice(0, 2).toUpperCase()}</span><div className="grow"><strong>{a.name}</strong><small>{a.engine} · {a.auth_method}</small></div><StatePill value={a.health}/></div>)}</div> : <Empty title="No accounts configured" detail="Add an account to start routing requests."/>}
        {data && data.accounts.length > 0 && <><div className="engine-counts">{Object.entries(data.accounts.reduce<Record<string, number>>((counts, a) => ({ ...counts, [a.engine]: (counts[a.engine] ?? 0) + 1 }), {})).map(([engine, count]) => <span key={engine}>{engine}<b>{count}</b></span>)}</div><div className="engine-counts health-counts">{Object.entries(data.accounts.reduce<Record<string, number>>((counts, a) => ({ ...counts, [a.health || 'unknown']: (counts[a.health || 'unknown'] ?? 0) + 1 }), {})).map(([health, count]) => <span key={health}>{health}<b>{count}</b></span>)}</div></>}
      </Panel>
      <Panel title="Recent requests" meta={<Link className="text-link" to="/usage">View usage ↗</Link>}>
        {data?.requests.length ? <div className="table-scroll"><table><thead><tr><th>PROFILE</th><th>ENGINE</th><th>STATUS</th><th>DURATION</th></tr></thead><tbody>{data.requests.map(r => <tr key={r.id}><td><strong>{r.profile}</strong><small className="cell-sub">{r.kind}</small></td><td>{r.engine ?? '—'}</td><td><StatePill value={r.status}/></td><td>{formatDuration(r.duration_ms)}</td></tr>)}</tbody></table></div> : <Empty title="No requests yet" detail="Recent activity will appear here."/>}
      </Panel>
    </div>
    <div className="footnote">Failure rate is calculated from all requests currently returned by the usage summary.</div>
  </div>
}
function Metric({ label, value, detail, accent }: { label: string; value?: number; detail: string; accent: string }) { return <div className={`metric-card ${accent}`}><div className="metric-label">{label}</div><div className="metric-value">{value ?? '—'}</div><div className="metric-detail">{detail}</div><span className="metric-mark"/></div> }
export function formatDuration(ms: number) { return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s` }
