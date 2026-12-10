const APP_KEYS_STORAGE = 'gateway.playground.appKeys'
const PRESELECT_APP_STORAGE = 'gateway.playground.preselectApp'

function readKeyMap(): Record<string, string> {
  if (typeof window === 'undefined') return {}
  try {
    const raw = sessionStorage.getItem(APP_KEYS_STORAGE)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as unknown
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const result: Record<string, string> = {}
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === 'string' && v) result[k] = v
    }
    return result
  } catch {
    return {}
  }
}

export function getRememberedAppKey(appId: string): string {
  if (!appId) return ''
  return readKeyMap()[appId] ?? ''
}

export function setRememberedAppKey(appId: string, key: string): void {
  if (typeof window === 'undefined' || !appId) return
  const map = readKeyMap()
  const trimmed = key.trim()
  if (trimmed) {
    map[appId] = trimmed
  } else {
    delete map[appId]
  }
  try {
    sessionStorage.setItem(APP_KEYS_STORAGE, JSON.stringify(map))
  } catch {
    // Ignore storage quota errors
  }
}

export function clearRememberedAppKey(appId: string): void {
  setRememberedAppKey(appId, '')
}

export function setPreselectedPlaygroundApp(appId: string): void {
  if (typeof window === 'undefined' || !appId) return
  try {
    sessionStorage.setItem(PRESELECT_APP_STORAGE, appId)
  } catch {
    // Ignore storage errors
  }
}

export function peekPreselectedPlaygroundApp(): string {
  if (typeof window === 'undefined') return ''
  try {
    return sessionStorage.getItem(PRESELECT_APP_STORAGE) || ''
  } catch {
    return ''
  }
}

export function clearPreselectedPlaygroundApp(): void {
  if (typeof window === 'undefined') return
  try {
    sessionStorage.removeItem(PRESELECT_APP_STORAGE)
  } catch {
    // Ignore storage errors
  }
}
