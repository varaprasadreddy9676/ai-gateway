import { useCallback, useEffect, useState } from 'react'

export type ThemeMode = 'system' | 'light' | 'dark'
export type ResolvedTheme = 'light' | 'dark'

const THEME_STORAGE_KEY = 'gateway.theme'
const THEME_EVENT = 'gateway:theme'

function readStoredTheme(): ThemeMode {
  if (typeof window === 'undefined') return 'system'
  const raw = localStorage.getItem(THEME_STORAGE_KEY)
  return raw === 'light' || raw === 'dark' || raw === 'system' ? raw : 'system'
}

export function resolveTheme(mode: ThemeMode): ResolvedTheme {
  if (mode === 'light' || mode === 'dark') return mode
  if (typeof window === 'undefined') return 'dark'
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function applyTheme(mode: ThemeMode): ResolvedTheme {
  const resolved = resolveTheme(mode)
  if (typeof document !== 'undefined') {
    document.documentElement.dataset.style = 'soft'
    document.documentElement.dataset.theme = resolved
    const meta = document.querySelector('meta[name="theme-color"]')
    if (meta) meta.setAttribute('content', resolved === 'dark' ? '#111111' : '#f7f7f7')
  }
  return resolved
}

// Apply immediately on module load so theme stays consistent without flicker.
applyTheme(readStoredTheme())

export function useTheme() {
  const [theme, setThemeState] = useState<ThemeMode>(readStoredTheme)
  const [resolvedTheme, setResolvedTheme] = useState<ResolvedTheme>(() => resolveTheme(readStoredTheme()))

  const setTheme = useCallback((next: ThemeMode) => {
    localStorage.setItem(THEME_STORAGE_KEY, next)
    const resolved = applyTheme(next)
    setThemeState(next)
    setResolvedTheme(resolved)
    window.dispatchEvent(new CustomEvent<ThemeMode>(THEME_EVENT, { detail: next }))
  }, [])

  useEffect(() => {
    const media = window.matchMedia('(prefers-color-scheme: dark)')

    const sync = (nextMode: ThemeMode) => {
      setThemeState(nextMode)
      setResolvedTheme(applyTheme(nextMode))
    }

    const onMediaChange = () => {
      if (readStoredTheme() === 'system') {
        setResolvedTheme(applyTheme('system'))
      }
    }

    const onThemeEvent = (event: Event) => {
      const detail = (event as CustomEvent<ThemeMode>).detail
      if (detail === 'light' || detail === 'dark' || detail === 'system') {
        sync(detail)
      }
    }

    const onStorage = (event: StorageEvent) => {
      if (event.key === THEME_STORAGE_KEY) {
        sync(readStoredTheme())
      }
    }

    media.addEventListener('change', onMediaChange)
    window.addEventListener(THEME_EVENT, onThemeEvent)
    window.addEventListener('storage', onStorage)
    return () => {
      media.removeEventListener('change', onMediaChange)
      window.removeEventListener(THEME_EVENT, onThemeEvent)
      window.removeEventListener('storage', onStorage)
    }
  }, [])

  return { theme, resolvedTheme, setTheme }
}
