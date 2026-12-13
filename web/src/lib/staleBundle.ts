const RECOVERY_KEY = 'gateway.staleBundleReloadAt'
const RETRY_WINDOW_MS = 60_000

/** True when the browser failed to load a JS chunk from an older console build. */
export function isStaleBundleError(value: unknown): boolean {
  const text = value instanceof Error ? `${value.name} ${value.message}` : String(value ?? '')
  return /chunkloaderror|failed to fetch dynamically imported module|importing a module script failed|error loading dynamically imported module|loading chunk|dynamically imported module/i.test(text)
}

function recoverFromStaleBundle(): boolean {
  try {
    const previous = Number(sessionStorage.getItem(RECOVERY_KEY) || 0)
    if (Number.isFinite(previous) && Date.now() - previous < RETRY_WINDOW_MS) return false
    sessionStorage.setItem(RECOVERY_KEY, String(Date.now()))
  } catch {
    // Storage may be unavailable in private contexts; a single reload is still safe.
  }
  window.location.reload()
  return true
}

/**
 * A gateway redeploy replaces hashed route chunks. A tab opened before the deploy can still
 * request an old chunk. Vite emits `vite:preloadError` for that case; browser module errors are
 * caught as a fallback. Reload once immediately, with a short guard so a genuinely broken build
 * cannot put the tab into a reload loop.
 */
export function installStaleBundleRecovery(): void {
  if (typeof window === 'undefined') return

  window.addEventListener('vite:preloadError', (event) => {
    event.preventDefault()
    recoverFromStaleBundle()
  })

  window.addEventListener(
    'error',
    (event) => {
      if (isStaleBundleError(event.error ?? event.message)) recoverFromStaleBundle()
    },
    true,
  )

  window.addEventListener('unhandledrejection', (event) => {
    if (isStaleBundleError(event.reason)) recoverFromStaleBundle()
  })
}
