import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, Outlet, useLocation, useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { motion } from 'motion/react'
import {
  Activity,
  AppWindow,
  ChevronLeft,
  ChevronRight,
  Home,
  Laptop,
  LogOut,
  Moon,
  MoreHorizontal,
  Play,
  Route as RouteIcon,
  Search,
  Settings2,
  ShieldCheck,
  Sun,
  UserCheck,
  type LucideIcon,
} from 'lucide-react'
import {
  ApiError,
  createApi,
  registerSessionExpiredHandler,
  setMemoryCSRFToken,
  type AuthMe,
  type SystemInfo,
} from '../api'
import { Banner, Badge, Button, Card, IconButton, Kbd, SegmentedControl, Sheet, StatusPill } from '../components'
import { clearAdminToken, getAdminToken } from '../lib/auth'
import { useTheme, type ThemeMode } from '../lib/useTheme'
import { AdminGate } from './AdminGate'
import { AuthContext, buildAuthState } from './AuthContext'
import { CommandPalette } from './CommandPalette'

const SIDEBAR_STORAGE_KEY = 'gateway.sidebarCollapsed'

interface NavItem {
  label: string
  to: string
  icon: LucideIcon
}

const NAV_ITEMS: NavItem[] = [
  { label: 'Home', to: '/', icon: Home },
  { label: 'Accounts', to: '/accounts', icon: ShieldCheck },
  { label: 'Apps', to: '/apps', icon: AppWindow },
  { label: 'Profiles', to: '/profiles', icon: RouteIcon },
  { label: 'Playground', to: '/playground', icon: Play },
  { label: 'Activity', to: '/activity', icon: Activity },
  { label: 'System', to: '/system', icon: Settings2 },
]

const MOBILE_PRIMARY_PATHS = ['/', '/accounts', '/apps', '/playground', '/activity']

function isNavActive(activePath: string, itemTo: string): boolean {
  if (itemTo === '/') return activePath === '/'
  return activePath === itemTo || activePath.startsWith(`${itemTo}/`)
}

function resolvePageTitle(activePath: string): string {
  if (activePath === '/') return 'Home'
  const match = NAV_ITEMS.find((item) => item.to !== '/' && isNavActive(activePath, item.to))
  return match?.label ?? 'Console'
}

function getSystemHealth(data?: SystemInfo, isError?: boolean, isLoading?: boolean) {
  if (isLoading && !data) return { status: 'queued', label: 'Checking' }
  if (isError || !data) return { status: 'unknown', label: 'Unknown' }
  const hasDownService = data.services.some((s) => s.status === 'down')
  if (data.worker.online && !hasDownService) {
    return { status: 'connected', label: 'Healthy' }
  }
  return { status: 'expired', label: 'Degraded' }
}

export function Shell() {
  const [token, setToken] = useState<string>(getAdminToken)
  const [identityOverride, setIdentityOverride] = useState<AuthMe | null>(null)
  const [authNotice, setAuthNotice] = useState<string | undefined>(undefined)
  const [sessionExpired, setSessionExpired] = useState(false)
  const [reauthOpen, setReauthOpen] = useState(false)
  const [collapsed, setCollapsed] = useState<boolean>(
    () => localStorage.getItem(SIDEBAR_STORAGE_KEY) === 'true',
  )
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [adminMenuOpen, setAdminMenuOpen] = useState(false)
  const [moreOpen, setMoreOpen] = useState(false)

  const menuRef = useRef<HTMLDivElement>(null)
  const navigate = useNavigate()
  const location = useLocation()
  const queryClient = useQueryClient()
  const { theme, setTheme } = useTheme()

  const activePath = location.pathname.replace(/^\/console/, '') || '/'
  const pageTitle = activePath === '/login' ? 'Sign in' : resolvePageTitle(activePath)
  const api = useMemo(() => createApi(token), [token])

  useEffect(() => {
    document.title = `${pageTitle} | gateway console`
  }, [pageTitle])

  const authCfgQuery = useQuery({
    queryKey: ['auth-config'],
    queryFn: ({ signal }) => api.authConfig(signal),
    retry: false,
    staleTime: 60_000,
  })

  const meQuery = useQuery({
    queryKey: ['me', token],
    queryFn: async ({ signal }) => {
      try {
        const res = await api.me(signal)
        if (res.csrf_token) setMemoryCSRFToken(res.csrf_token)
        return res
      } catch (err) {
        if (token && err instanceof ApiError && err.status === 404) {
          return {
            subject: 'admin',
            email: '',
            name: 'Admin',
            role: 'admin',
            auth_method: 'token',
          } satisfies AuthMe
        }
        throw err
      }
    },
    retry: false,
  })

  const activeIdentity = identityOverride ?? meQuery.data ?? null
  const authState = useMemo(() => buildAuthState(activeIdentity), [activeIdentity])
  const isAuthenticated = Boolean(activeIdentity)

  useEffect(() => {
    registerSessionExpiredHandler(() => {
      setSessionExpired(true)
      setAuthNotice('Your session expired. Sign in again to keep editing without losing your place.')
    })
    return () => registerSessionExpiredHandler(null)
  }, [])

  const system = useQuery({
    queryKey: ['system', token, activeIdentity?.subject],
    queryFn: ({ signal }) => api.system(signal),
    enabled: isAuthenticated && !authState.isAppOwner,
    retry: false,
  })

  useEffect(() => {
    if (system.error instanceof ApiError && system.error.status === 401) {
      if (activeIdentity) {
        setSessionExpired(true)
        setAuthNotice('Your session expired. Sign in again to continue.')
      } else {
        clearAdminToken()
        setToken('')
      }
    }
  }, [system.error, activeIdentity])

  useEffect(() => {
    if (!adminMenuOpen) return
    const onPointerDown = (e: MouseEvent) => {
      if (!menuRef.current?.contains(e.target as Node)) setAdminMenuOpen(false)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setAdminMenuOpen(false)
    }
    window.addEventListener('mousedown', onPointerDown)
    window.addEventListener('keydown', onKeyDown)
    return () => {
      window.removeEventListener('mousedown', onPointerDown)
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [adminMenuOpen])

  function toggleSidebar() {
    setCollapsed((prev) => {
      const next = !prev
      localStorage.setItem(SIDEBAR_STORAGE_KEY, String(next))
      return next
    })
  }

  async function handleSignOut() {
    try {
      await api.logout()
    } catch {
      // Clear local session state even if server already expired it.
    }
    clearAdminToken()
    setMemoryCSRFToken('')
    setToken('')
    setIdentityOverride(null)
    setSessionExpired(false)
    setReauthOpen(false)
    setAdminMenuOpen(false)
    setMoreOpen(false)
    setAuthNotice(undefined)
    queryClient.clear()
  }

  function handleAuthenticated(nextToken: string, identity?: AuthMe) {
    setAuthNotice(undefined)
    setSessionExpired(false)
    setReauthOpen(false)
    if (identity) {
      setIdentityOverride(identity)
      queryClient.setQueryData(['me', nextToken], identity)
    }
    setToken(nextToken)
    void queryClient.invalidateQueries({ queryKey: ['me'] })
    void queryClient.invalidateQueries({ queryKey: ['system'] })
    if (activePath === '/login') {
      void navigate({ to: identity?.role === 'app-owner' ? '/apps' : '/' })
    }
  }

  if (meQuery.isPending && !identityOverride) {
    return (
      <div className="g-gate">
        <Card variant="plain" className="g-gate-card">
          <div className="g-muted">Checking session…</div>
        </Card>
      </div>
    )
  }

  if (!isAuthenticated || activePath === '/login') {
    if (isAuthenticated && activePath === '/login') {
      void navigate({ to: authState.isAppOwner ? '/apps' : '/' })
    }
    return (
      <AdminGate
        notice={authNotice}
        authConfig={authCfgQuery.data}
        onAuthenticated={handleAuthenticated}
      />
    )
  }

  const visibleNavItems = authState.isAppOwner
    ? NAV_ITEMS.filter((item) => item.to === '/apps' || item.to === '/activity')
    : NAV_ITEMS

  const routeForbidden =
    authState.isAppOwner &&
    !activePath.startsWith('/apps') &&
    !activePath.startsWith('/activity')

  const health = authState.isAppOwner
    ? { status: 'connected' as const, label: 'Scoped' }
    : getSystemHealth(system.data, system.isError, system.isLoading)
  const gatewayVersion =
    system.data?.services.find((s) => s.version)?.version ?? 'v1'

  const themeOptions: { value: ThemeMode; label: string; icon: ReactNode }[] = [
    { value: 'system', label: 'System', icon: <Laptop size={13} aria-hidden="true" /> },
    { value: 'light', label: 'Light', icon: <Sun size={13} aria-hidden="true" /> },
    { value: 'dark', label: 'Dark', icon: <Moon size={13} aria-hidden="true" /> },
  ]

  const ThemeIcon = theme === 'light' ? Sun : theme === 'dark' ? Moon : Laptop
  const nextTheme: ThemeMode = theme === 'system' ? 'dark' : theme === 'dark' ? 'light' : 'system'

  const mobilePrimaryItems = visibleNavItems.filter((item) => MOBILE_PRIMARY_PATHS.includes(item.to))

  const userDisplay = activeIdentity?.name || activeIdentity?.email || activeIdentity?.subject || 'Admin'
  const userSub = activeIdentity?.email && activeIdentity.email !== userDisplay ? activeIdentity.email : activeIdentity?.auth_method === 'oidc' ? 'SSO session' : 'Break-glass token'

  return (
    <AuthContext.Provider value={authState}>
    <div className="g-shell">
      <a href="#main-content" className="g-skip-link">
        Skip to content
      </a>
      <header className="g-topbar">
        <div className="g-topbar-left">
          <div className="g-topbar-crumb">
            <span>Console</span>
            <span aria-hidden="true">/</span>
            <span className="g-topbar-crumb-current">{pageTitle}</span>
          </div>
        </div>

        <div className="g-topbar-actions">
          <button
            type="button"
            className="g-cmd-trigger"
            onClick={() => setPaletteOpen(true)}
            aria-label="Open command palette"
          >
            <Search size={14} aria-hidden="true" />
            <span className="g-hide-sm">Search…</span>
            <Kbd className="g-hide-sm">⌘K</Kbd>
          </button>

          <IconButton
            aria-label={`Theme: ${theme}. Switch to ${nextTheme}`}
            variant="secondary"
            size="sm"
            onClick={() => setTheme(nextTheme)}
            className="g-hide-sm"
          >
            <ThemeIcon size={15} aria-hidden="true" />
          </IconButton>

            {!authState.isAppOwner && (
              <Link to="/system" aria-label={`Gateway status: ${health.label}`}>
                <StatusPill status={health.status} label={health.label} />
              </Link>
            )}

            <div className="g-menu-wrap" ref={menuRef}>
              <IconButton
                aria-label="Admin menu"
                aria-expanded={adminMenuOpen}
                aria-haspopup="menu"
                variant="secondary"
                size="sm"
                onClick={() => setAdminMenuOpen((prev) => !prev)}
              >
                <UserCheck size={15} aria-hidden="true" />
              </IconButton>
              {adminMenuOpen && (
                <div className="g-menu-popover" role="menu" aria-label="Admin actions">
                  <div style={{ padding: 'var(--space-2) var(--space-3)', borderBottom: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 2 }}>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 'var(--space-2)' }}>
                      <strong style={{ fontSize: 'var(--text-xs)' }}>{userDisplay}</strong>
                      <Badge variant={authState.isAdmin ? 'accent' : authState.isViewer ? 'neutral' : 'info'}>
                        {activeIdentity?.role}
                      </Badge>
                    </div>
                    <span className="g-muted" style={{ fontSize: 11 }}>{userSub}</span>
                  </div>
                  {!authState.isAppOwner && (
                    <button
                      type="button"
                      role="menuitem"
                      className="g-menu-item"
                      onClick={() => {
                        setAdminMenuOpen(false)
                        void navigate({ to: '/system', search: { tab: 'settings' } as never })
                      }}
                    >
                      <Settings2 size={14} aria-hidden="true" />
                      <span>System & settings</span>
                    </button>
                  )}
                  <button
                    type="button"
                    role="menuitem"
                    className="g-menu-item is-danger"
                    onClick={() => void handleSignOut()}
                  >
                    <LogOut size={14} aria-hidden="true" />
                    <span>Sign out</span>
                  </button>
                </div>
              )}
            </div>
        </div>
      </header>

      <div className="g-shell-body">
        <aside
          className={`g-sidebar${collapsed ? ' is-collapsed' : ''}`}
          aria-label="Sidebar"
        >
          <div className="g-sidebar-brand">
            <div className="g-brand-lockup">
              <span className="g-brand-mark" aria-hidden="true">
                g
              </span>
              <span className="g-brand-name">gateway</span>
            </div>
            <IconButton
              aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
              variant="ghost"
              size="sm"
              onClick={toggleSidebar}
            >
              {collapsed ? <ChevronRight size={15} /> : <ChevronLeft size={15} />}
            </IconButton>
          </div>

          <nav className="g-nav-list" aria-label="Primary">
            {visibleNavItems.map((item) => {
              const Icon = item.icon
              const active = isNavActive(activePath, item.to)
              return (
                <Link
                  key={item.to}
                  to={item.to as never}
                  className={`g-nav-item${active ? ' is-active' : ''}`}
                  title={collapsed ? item.label : undefined}
                  aria-current={active ? 'page' : undefined}
                >
                  {active && (
                    <motion.span
                      layoutId="g-sidebar-active"
                      className="g-nav-indicator"
                      transition={{ type: 'spring', stiffness: 460, damping: 36 }}
                    />
                  )}
                  <span className="g-nav-item-content">
                    <Icon size={17} aria-hidden="true" />
                    <span className="g-nav-label">{item.label}</span>
                  </span>
                </Link>
              )
            })}
          </nav>

          <div
            className="g-sidebar-foot"
            title={`Gateway ${gatewayVersion} · ${health.label}`}
          >
            <span
              className="g-status-dot"
              style={{
                color:
                  health.status === 'connected'
                    ? 'var(--success)'
                    : health.status === 'expired'
                      ? 'var(--warn)'
                      : 'var(--text-3)',
              }}
              aria-hidden="true"
            />
            <span className="g-sidebar-foot-text">Gateway {gatewayVersion}</span>
          </div>
        </aside>

        <main id="main-content" tabIndex={-1} className="g-main">
          <motion.div
            key={location.pathname}
            className="g-page"
            initial={{ opacity: 0, y: 6 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.18, ease: [0.16, 1, 0.3, 1] }}
          >
            {sessionExpired && (
              <div style={{ marginBottom: 'var(--space-4)' }}>
                <Banner
                  tone="warning"
                  art={null}
                  dismissible={false}
                  title="Your session expired"
                  description="Sign in again to resume without losing any unsaved edits on this page."
                  action={{ label: 'Sign in again', onClick: () => setReauthOpen(true) }}
                />
              </div>
            )}
            {routeForbidden ? (
              <Card variant="plain">
                <h2 className="g-card-title">403 — Access restricted</h2>
                <p className="g-card-desc">
                  Your current role (<code className="g-mono">{authState.role}</code>) does not have permission to open this page.
                </p>
                <div style={{ marginTop: 'var(--space-4)' }}>
                  <Button variant="primary" onClick={() => void navigate({ to: authState.isAppOwner ? '/apps' : '/' })}>
                    Return to allowed area
                  </Button>
                </div>
              </Card>
            ) : (
              <Outlet />
            )}
          </motion.div>
        </main>
      </div>

      <nav className="g-mobile-nav" aria-label="Mobile">
        {mobilePrimaryItems.map((item) => {
          const Icon = item.icon
          const active = isNavActive(activePath, item.to)
          return (
            <Link
              key={item.to}
              to={item.to as never}
              className={`g-mobile-tab${active ? ' is-active' : ''}`}
              aria-current={active ? 'page' : undefined}
            >
              <Icon size={18} aria-hidden="true" />
              <span>{item.label}</span>
            </Link>
          )
        })}
        <button
          type="button"
          className={`g-mobile-tab${moreOpen ? ' is-active' : ''}`}
          aria-label="More navigation and settings"
          onClick={() => setMoreOpen(true)}
        >
          <MoreHorizontal size={18} aria-hidden="true" />
          <span>More</span>
        </button>
      </nav>

      <Sheet
        open={moreOpen}
        onOpenChange={setMoreOpen}
        title="Navigation & preferences"
        description="Access additional pages, appearance settings, and admin session."
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-5)' }}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-2)' }}>
            <span className="g-field-label">Pages</span>
            <Link
              to="/profiles"
              className="g-nav-item"
              onClick={() => setMoreOpen(false)}
            >
              <span className="g-nav-item-content">
                <RouteIcon size={17} aria-hidden="true" />
                <span>Profiles</span>
              </span>
            </Link>
            <Link
              to="/system"
              className="g-nav-item"
              onClick={() => setMoreOpen(false)}
            >
              <span className="g-nav-item-content">
                <Settings2 size={17} aria-hidden="true" />
                <span>System</span>
              </span>
            </Link>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-2)' }}>
            <span className="g-field-label">Theme</span>
            <SegmentedControl
              ariaLabel="Theme"
              value={theme}
              onChange={setTheme}
              options={themeOptions}
            />
          </div>

          <Button
            variant="danger"
            icon={<LogOut size={15} />}
            onClick={handleSignOut}
            fullWidth
          >
            Sign out
          </Button>
        </div>
      </Sheet>

      <Sheet
        open={reauthOpen}
        onOpenChange={setReauthOpen}
        title="Re-authenticate session"
        description="Sign in again to keep working on this page."
      >
        <AdminGate
          inline
          notice={authNotice}
          authConfig={authCfgQuery.data}
          onAuthenticated={handleAuthenticated}
        />
      </Sheet>

      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
    </AuthContext.Provider>
  )
}
