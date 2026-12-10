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
import { ApiError, createApi, type SystemInfo } from '../api'
import { Button, IconButton, Kbd, SegmentedControl, Sheet, StatusPill } from '../components'
import { clearAdminToken, getAdminToken } from '../lib/auth'
import { useTheme, type ThemeMode } from '../lib/useTheme'
import { AdminGate } from './AdminGate'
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
  const [authNotice, setAuthNotice] = useState<string | undefined>(undefined)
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
  const pageTitle = resolvePageTitle(activePath)
  const api = useMemo(() => createApi(token), [token])

  useEffect(() => {
    document.title = `${pageTitle} | gateway console`
  }, [pageTitle])

  const system = useQuery({
    queryKey: ['system', token],
    queryFn: ({ signal }) => api.system(signal),
    enabled: Boolean(token),
    retry: false,
  })

  useEffect(() => {
    if (system.error instanceof ApiError && system.error.status === 401) {
      clearAdminToken()
      setToken('')
      setAuthNotice('Your admin token was rejected or expired. Sign in again to continue.')
    }
  }, [system.error])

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

  function handleSignOut() {
    clearAdminToken()
    setToken('')
    setAdminMenuOpen(false)
    setMoreOpen(false)
    setAuthNotice(undefined)
    queryClient.clear()
  }

  function handleAuthenticated(nextToken: string) {
    setAuthNotice(undefined)
    setToken(nextToken)
    void queryClient.invalidateQueries({ queryKey: ['system'] })
  }

  if (!token) {
    return <AdminGate notice={authNotice} onAuthenticated={handleAuthenticated} />
  }

  const health = getSystemHealth(system.data, system.isError, system.isLoading)
  const gatewayVersion =
    system.data?.services.find((s) => s.version)?.version ?? 'v1'

  const themeOptions: { value: ThemeMode; label: string; icon: ReactNode }[] = [
    { value: 'system', label: 'System', icon: <Laptop size={13} aria-hidden="true" /> },
    { value: 'light', label: 'Light', icon: <Sun size={13} aria-hidden="true" /> },
    { value: 'dark', label: 'Dark', icon: <Moon size={13} aria-hidden="true" /> },
  ]

  const ThemeIcon = theme === 'light' ? Sun : theme === 'dark' ? Moon : Laptop
  const nextTheme: ThemeMode = theme === 'system' ? 'dark' : theme === 'dark' ? 'light' : 'system'

  const mobilePrimaryItems = NAV_ITEMS.filter((item) => MOBILE_PRIMARY_PATHS.includes(item.to))

  return (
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

          <Link to="/system" aria-label={`Gateway status: ${health.label}`}>
            <StatusPill status={health.status} label={health.label} />
          </Link>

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
                <button
                  type="button"
                  role="menuitem"
                  className="g-menu-item is-danger"
                  onClick={handleSignOut}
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
            {NAV_ITEMS.map((item) => {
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
            <Outlet />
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

      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  )
}
