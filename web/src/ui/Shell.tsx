import { useEffect, useMemo, useState } from 'react'
import { Link, Outlet, useNavigate, useLocation } from '@tanstack/react-router'
import { Suspense } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Dialog } from '@base-ui/react/dialog'
import { Activity, Bot, ChevronLeft, ChevronRight, Command, Eye, EyeOff, Gauge, KeyRound, LayoutDashboard, ListFilter, LogOut, Menu, MoreHorizontal, Server, Settings, Shield, X, type LucideIcon } from 'lucide-react'
import { Toaster } from 'sonner'
import { ApiError, createApi } from '../api'
import { Select } from './Select'

type NavItem = readonly [string,string,LucideIcon]
const navGroups:{label:string;items:readonly NavItem[]}[]=[
 {label:'Workspace',items:[['Overview','/',LayoutDashboard],['Accounts','/accounts',Shield],['Profiles','/profiles',ListFilter],['Applications','/applications',KeyRound],['Playground','/playground',Bot]] as const},
 {label:'Monitor',items:[['Activity','/activity',Activity],['Usage','/usage',Gauge]] as const},
 {label:'System',items:[['Services','/services',Server],['Settings','/settings',Settings]] as const},
]
const tokenKey='gateway.adminToken'
function getToken(){return localStorage.getItem(tokenKey)||''}
function useApi(){return useMemo(()=>createApi(getToken()),[getToken()])}
function useSystem(){const api=useApi();return useQuery({queryKey:['system'],queryFn:({signal})=>api.system(signal),retry:false})}

export function ConsoleLayout() {
  const [token, setToken] = useState(getToken)
  const [collapsed, setCollapsed] = useState(localStorage.getItem('gateway.sidebarCollapsed') === 'true')
  const [mobileOpen, setMobileOpen] = useState(false)
  const [theme, setTheme] = useState(localStorage.getItem('gateway.theme') || 'system')
  const [loginOpen, setLoginOpen] = useState(!token)
  const [tokenDraft, setTokenDraft] = useState('')
  const [visible, setVisible] = useState(false)
  const [adminMenu,setAdminMenu]=useState(false)
  const system = useSystem()
  const navigate = useNavigate()
  const location = useLocation()
  const activePath = location.pathname.replace(/^\/console/, '') || '/'
  useEffect(() => { const syncTheme=(event:Event)=>setTheme((event as CustomEvent<string>).detail); window.addEventListener('gateway:theme',syncTheme); const media=matchMedia('(prefers-color-scheme: dark)'); const apply=()=>{document.documentElement.dataset.theme=theme==='system'?(media.matches?'dark':'light'):theme}; apply(); if(theme==='system')media.addEventListener('change',apply); localStorage.setItem('gateway.theme',theme); return ()=>{media.removeEventListener('change',apply);window.removeEventListener('gateway:theme',syncTheme)} }, [theme])
  useEffect(() => { if (system.error instanceof ApiError && system.error.status === 401) { localStorage.removeItem(tokenKey); setToken(''); setLoginOpen(true) } }, [system.error])
  function logout() { localStorage.removeItem(tokenKey); setToken(''); setLoginOpen(true); setAdminMenu(false) }
  function saveToken(e: React.FormEvent) { e.preventDefault(); const t = tokenDraft.trim(); if (!t) return; localStorage.setItem(tokenKey, t); setToken(t); setLoginOpen(false); window.location.reload() }
  return <div className="app-shell">
    <header className="topbar"><div className="brand"><button className="icon-button mobile-menu" aria-label="Open navigation" onClick={() => setMobileOpen(!mobileOpen)}><Menu size={18}/></button><span className="brand-mark">g</span><b>gateway</b><span className="version">console</span></div><div className="top-actions"><button className="command-button" onClick={() => { const q = prompt('Go to a screen'); const target = navGroups.flatMap(g => g.items).find(i => i[0].toLowerCase().includes((q || '').toLowerCase())); if (target) void navigate({ to: target[1] }) }}><Command size={14}/> <span>Quick search</span><kbd>⌘ K</kbd></button><Select label="Theme" value={theme} onChange={setTheme} options={[{value:"system",label:"System"},{value:"light",label:"Light"},{value:"dark",label:"Dark"}]}/><span className="health-dot-wrap" title={system.data ? system.data.worker.online ? 'Worker online' : 'Worker offline' : system.isError ? 'System health unknown' : 'Checking system'}><i className={`health-dot ${system.data?.worker.online ? 'up' : system.data?.worker.online === false ? 'down' : 'unknown'}`}/><span>{system.data?.worker.online ? 'Healthy' : system.data?.worker.online === false ? 'Unhealthy' : 'Unknown'}</span></span><div className="admin-menu-wrap"><button className="icon-button" aria-label="Admin menu" title="Admin menu" aria-expanded={adminMenu} onClick={() => setAdminMenu(!adminMenu)}><MoreHorizontal size={18}/></button>{adminMenu&&<div className="admin-menu"><button onClick={()=>{setAdminMenu(false);void navigate({to:"/settings"})}}><Settings size={14}/>Preferences</button><button onClick={logout}><LogOut size={14}/>Log out</button></div>}</div></div></header>
    <div className="shell-body"><aside className={`sidebar ${collapsed ? 'collapsed' : ''} ${mobileOpen ? 'mobile-open' : ''}`}><button className="collapse-button" aria-label="Collapse sidebar" onClick={() => { const next = !collapsed; setCollapsed(next); localStorage.setItem('gateway.sidebarCollapsed', String(next)) }}>{collapsed ? <ChevronRight size={16}/> : <ChevronLeft size={16}/>}</button>{navGroups.map(group => <div className="nav-group" key={group.label}><div className="nav-label">{collapsed ? group.label.slice(0,1) : group.label}</div>{group.items.map(([label, path, Icon]) => <Link key={path} to={path} onClick={() => setMobileOpen(false)} className={`nav-item ${activePath === path ? 'active' : ''}`} title={collapsed ? label : undefined}><Icon size={16}/><span>{label}</span></Link>)}</div>)}<div className="sidebar-foot"><span>Docs and guides</span><small>API version 1</small></div></aside><main className="main-content"><Suspense fallback={<RouteSkeleton path={activePath}/> }><Outlet/></Suspense></main></div>
    <Toaster position="bottom-right" theme={document.documentElement.dataset.theme as 'light' | 'dark'}/>
    {loginOpen && <Dialog.Root open onOpenChange={setLoginOpen}><Dialog.Portal><Dialog.Backdrop className="modal-backdrop"/><Dialog.Popup className="modal" aria-labelledby="admin-title"><div className="modal-head"><div><Dialog.Title id="admin-title" className="dialog-title">Admin access</Dialog.Title><Dialog.Description className="dialog-description">Enter the gateway admin token to manage this instance.</Dialog.Description></div><button className="icon-button" aria-label="Close" onClick={() => setLoginOpen(false)}><X size={17}/></button></div><form onSubmit={saveToken}><label className="field-label" htmlFor="admin-token">Admin token</label><div className="secret-input"><input id="admin-token" autoComplete="off" type={visible ? 'text' : 'password'} value={tokenDraft} onChange={e => setTokenDraft(e.target.value)} placeholder="Paste token"/><button className="icon-button" type="button" aria-label={visible ? 'Hide token' : 'Show token'} onClick={() => setVisible(!visible)}>{visible ? <EyeOff size={16}/> : <Eye size={16}/>}</button></div><p className="help-text">Stored in this browser only. It is sent only to this gateway's admin API.</p><button className="button primary full" type="submit">Continue</button></form></Dialog.Popup></Dialog.Portal></Dialog.Root>}
    {!token && !loginOpen && <button className="button primary floating-login" onClick={() => setLoginOpen(true)}>Enter admin token</button>}
  </div>
}


function RouteSkeleton({path}:{path:string}){const title=({ '/':'Overview','/accounts':'Accounts','/profiles':'Profiles','/applications':'Applications','/playground':'Playground','/activity':'Activity','/usage':'Usage','/services':'Services','/settings':'Settings','/setup':'First-run setup'} as Record<string,string>)[path]||'Loading';return <div className="page-wrap" aria-busy="true"><div className="page-header"><div><h1>{title}</h1><p>Loading page data…</p></div></div><div className="skeleton-list" aria-label={`Loading ${title}`}>{Array.from({length:5},(_,i)=><div className="skeleton-row" key={i}/>)}</div></div>}
