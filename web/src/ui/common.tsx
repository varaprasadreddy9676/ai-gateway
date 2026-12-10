import { createContext, useContext, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, NavLink, useNavigate } from 'react-router-dom'
import { createApi, type Api } from '../api'

const ApiContext = createContext<Api | null>(null)
export function useApi() { const value = useContext(ApiContext); if (!value) throw new Error('API is unavailable'); return value }

const nav = [
  ['/', 'Overview', '01'], ['/accounts', 'Accounts', '02'], ['/applications', 'Applications', '03'],
  ['/profiles', 'Profiles', '04'], ['/usage', 'Usage', '05'], ['/playground', 'Playground', '06'],
]

export function AppShell({ token, onLogout, children }: { token: string; onLogout: () => void; children: ReactNode }) {
  const api = useMemo(() => createApi(token), [token])
  return <ApiContext.Provider value={api}>
    <div className="shell">
      <aside className="sidebar">
        <Link className="brand" to="/"><span className="brand-mark">g</span><span>gateway<span className="brand-sub">CONTROL PLANE</span></span></Link>
        <div className="nav-label">WORKSPACE</div>
        <nav>{nav.map(([to, label, n]) => <NavLink key={to} to={to} end={to === '/'} className={({ isActive }) => `nav-link${isActive ? ' active' : ''}`}><span className="nav-num">{n}</span>{label}</NavLink>)}</nav>
        <div className="sidebar-foot"><span className="status-dot"/>Service console<span className="version">INC 01</span></div>
      </aside>
      <main className="main-area"><header className="topbar"><div><span className="crumb">AI GATEWAY</span><span className="slash">/</span><span>ADMIN CONSOLE</span></div><button className="quiet-button" onClick={onLogout}>Sign out</button></header>{children}</main>
    </div>
  </ApiContext.Provider>
}

export function Login({ onLogin }: { onLogin: (token: string) => void }) {
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
  const navigate = useNavigate()
  return <main className="login-screen"><section className="login-card">
    <div className="brand login-brand"><span className="brand-mark">g</span><span>gateway<span className="brand-sub">ADMIN CONSOLE</span></span></div>
    <div className="eyebrow">SECURE ACCESS</div><h1>Operator sign in</h1><p className="muted">Enter the admin token configured for this gateway.</p>
    <form onSubmit={async (event) => { event.preventDefault(); setError(''); try { const response = await fetch('/admin/v1/accounts', { headers: { Authorization: `Bearer ${token}` } }); if (!response.ok) throw new Error('Token was rejected. Check the token and try again.'); onLogin(token); navigate('/') } catch (e) { setError(e instanceof Error ? e.message : 'Could not reach the gateway.') } }}>
      <label htmlFor="admin-token">Admin token</label><input id="admin-token" type="password" autoComplete="current-password" value={token} onChange={e => setToken(e.target.value)} required placeholder="Paste your admin token" />
      {error && <p role="alert" className="inline-error">{error}</p>}<button className="primary full" type="submit">Continue <span aria-hidden="true">→</span></button>
    </form><p className="login-note">The token is stored for this browser tab only.</p>
  </section></main>
}

export function PageHeader({ kicker, title, description, action }: { kicker: string; title: string; description: string; action?: ReactNode }) {
  return <div className="page-header"><div><div className="eyebrow">{kicker}</div><h1>{title}</h1><p className="muted">{description}</p></div>{action}</div>
}
export function Panel({ title, meta, children, className = '' }: { title: string; meta?: ReactNode; children: ReactNode; className?: string }) {
  return <section className={`panel ${className}`}><div className="panel-head"><h2>{title}</h2>{meta}</div>{children}</section>
}
export function Alert({ children, tone = 'error' }: { children: ReactNode; tone?: 'error' | 'info' | 'success' }) { return <div className={`alert ${tone}`} role={tone === 'error' ? 'alert' : 'status'}>{children}</div> }
export function Empty({ title, detail }: { title: string; detail: string }) { return <div className="empty"><span className="empty-mark">—</span><strong>{title}</strong><span>{detail}</span></div> }
export function StatePill({ value }: { value: string }) { const tone = /healthy|succeeded|enabled|active/i.test(value) ? 'good' : /failed|error|disabled|unhealthy/i.test(value) ? 'bad' : 'neutral'; return <span className={`pill ${tone}`}>{value || 'unknown'}</span> }
export function useReload() { return useState(0) }
