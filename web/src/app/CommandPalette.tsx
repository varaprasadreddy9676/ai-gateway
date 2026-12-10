import { useEffect, useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Command } from 'cmdk'
import {
  Activity,
  AppWindow,
  History,
  Home,
  Laptop,
  Moon,
  Play,
  Plus,
  Route as RouteIcon,
  Search,
  Settings2,
  ShieldCheck,
  Sun,
} from 'lucide-react'
import { Dialog, Kbd } from '../components'
import { useTheme, type ThemeMode } from '../lib/useTheme'

const RECENT_KEY = 'gateway.recentCommands'

interface PaletteItem {
  id: string
  label: string
  to?: string
  action?: () => void
  icon: ReactNode
  keywords?: string[]
}

interface StoredRecent {
  id: string
  label: string
  to: string
}

function readRecent(): StoredRecent[] {
  try {
    const raw = localStorage.getItem(RECENT_KEY)
    const parsed = raw ? (JSON.parse(raw) as unknown) : []
    return Array.isArray(parsed)
      ? parsed.filter(
          (x): x is StoredRecent =>
            Boolean(x && typeof x === 'object' && 'id' in x && 'label' in x && 'to' in x),
        )
      : []
  } catch {
    return []
  }
}

function pushRecent(entry: StoredRecent): StoredRecent[] {
  const next = [entry, ...readRecent().filter((item) => item.id !== entry.id)].slice(0, 4)
  try {
    localStorage.setItem(RECENT_KEY, JSON.stringify(next))
  } catch {
    // Ignore storage quota errors
  }
  return next
}

export interface CommandPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function CommandPalette({ open, onOpenChange }: CommandPaletteProps) {
  const navigate = useNavigate()
  const { setTheme } = useTheme()
  const [recent, setRecent] = useState<StoredRecent[]>(readRecent)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        onOpenChange(!open)
        return
      }
      if (event.key === '/' && !event.metaKey && !event.ctrlKey && !event.altKey) {
        const target = event.target as HTMLElement | null
        const tag = target?.tagName.toLowerCase()
        const isEditable =
          tag === 'input' ||
          tag === 'textarea' ||
          tag === 'select' ||
          Boolean(target?.isContentEditable)
        if (!isEditable && !open) {
          event.preventDefault()
          onOpenChange(true)
        }
      }
    }

    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, onOpenChange])

  function go(item: { id: string; label: string; to: string }) {
    setRecent(pushRecent(item))
    onOpenChange(false)
    void navigate({ to: item.to as never })
  }

  function pickTheme(mode: ThemeMode) {
    setTheme(mode)
    onOpenChange(false)
  }

  const pages: PaletteItem[] = [
    { id: 'page-home', label: 'Home', to: '/', icon: <Home size={15} /> },
    { id: 'page-accounts', label: 'Accounts', to: '/accounts', icon: <ShieldCheck size={15} /> },
    { id: 'page-apps', label: 'Apps', to: '/apps', icon: <AppWindow size={15} /> },
    { id: 'page-profiles', label: 'Profiles', to: '/profiles', icon: <RouteIcon size={15} /> },
    { id: 'page-playground', label: 'Playground', to: '/playground', icon: <Play size={15} /> },
    { id: 'page-activity', label: 'Activity', to: '/activity', icon: <Activity size={15} /> },
    { id: 'page-system', label: 'System', to: '/system', icon: <Settings2 size={15} /> },
  ]

  const actions: PaletteItem[] = [
    {
      id: 'act-account',
      label: 'Connect account',
      to: '/accounts',
      icon: <Plus size={15} />,
      keywords: ['login', 'provider', 'engine'],
    },
    {
      id: 'act-app',
      label: 'Create app',
      to: '/apps',
      icon: <Plus size={15} />,
      keywords: ['api key', 'application'],
    },
    {
      id: 'act-profile',
      label: 'New profile',
      to: '/profiles',
      icon: <Plus size={15} />,
      keywords: ['route', 'model', 'target'],
    },
    {
      id: 'act-playground',
      label: 'Run a test in Playground',
      to: '/playground',
      icon: <Play size={15} />,
      keywords: ['chat', 'task', 'prompt'],
    },
  ]

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      hideHeader
      size="md"
      ariaLabel="Command palette"
    >
      <Command className="g-cmdk-root" label="Command palette" loop>
        <div className="g-cmdk-input-row">
          <Search size={16} color="var(--text-3)" aria-hidden="true" />
          <Command.Input
            className="g-cmdk-input"
            placeholder="Jump to a page, run an action, or switch theme…"
            autoFocus
          />
          <Kbd>Esc</Kbd>
        </div>

        <Command.List className="g-cmdk-list">
          <Command.Empty className="g-cmdk-empty">No matching commands.</Command.Empty>

          {recent.length > 0 && (
            <Command.Group heading="Recent">
              {recent.map((item) => (
                <Command.Item
                  key={`recent-${item.id}`}
                  value={`recent ${item.label}`}
                  className="g-cmdk-item"
                  onSelect={() => go(item)}
                >
                  <span className="g-cmdk-item-left">
                    <History size={15} aria-hidden="true" />
                    <span>{item.label}</span>
                  </span>
                  <span className="g-field-hint">{item.to}</span>
                </Command.Item>
              ))}
            </Command.Group>
          )}

          <Command.Group heading="Pages">
            {pages.map((item) => (
              <Command.Item
                key={item.id}
                value={item.label}
                className="g-cmdk-item"
                onSelect={() => item.to && go({ id: item.id, label: item.label, to: item.to })}
              >
                <span className="g-cmdk-item-left">
                  {item.icon}
                  <span>{item.label}</span>
                </span>
                <span className="g-field-hint">{item.to}</span>
              </Command.Item>
            ))}
          </Command.Group>

          <Command.Group heading="Actions">
            {actions.map((item) => (
              <Command.Item
                key={item.id}
                value={item.label}
                keywords={item.keywords}
                className="g-cmdk-item"
                onSelect={() => item.to && go({ id: item.id, label: item.label, to: item.to })}
              >
                <span className="g-cmdk-item-left">
                  {item.icon}
                  <span>{item.label}</span>
                </span>
              </Command.Item>
            ))}
          </Command.Group>

          <Command.Group heading="Theme">
            <Command.Item
              value="Theme Dark"
              className="g-cmdk-item"
              onSelect={() => pickTheme('dark')}
            >
              <span className="g-cmdk-item-left">
                <Moon size={15} aria-hidden="true" />
                <span>Switch to Dark theme</span>
              </span>
            </Command.Item>
            <Command.Item
              value="Theme Light"
              className="g-cmdk-item"
              onSelect={() => pickTheme('light')}
            >
              <span className="g-cmdk-item-left">
                <Sun size={15} aria-hidden="true" />
                <span>Switch to Light theme</span>
              </span>
            </Command.Item>
            <Command.Item
              value="Theme System"
              className="g-cmdk-item"
              onSelect={() => pickTheme('system')}
            >
              <span className="g-cmdk-item-left">
                <Laptop size={15} aria-hidden="true" />
                <span>Follow System theme</span>
              </span>
            </Command.Item>
          </Command.Group>
        </Command.List>

        <div className="g-cmdk-foot">
          <div className="g-cmdk-hints">
            <span className="g-cmdk-hint">
              <Kbd>↑</Kbd>
              <Kbd>↓</Kbd>
              <span>Navigate</span>
            </span>
            <span className="g-cmdk-hint">
              <Kbd>↵</Kbd>
              <span>Open</span>
            </span>
            <span className="g-cmdk-hint">
              <Kbd>Esc</Kbd>
              <span>Close</span>
            </span>
          </div>
          <span>Gateway Console</span>
        </div>
      </Command>
    </Dialog>
  )
}
