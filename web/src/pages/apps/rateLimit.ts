export const MAX_KEY_RATE_LIMIT = 1_000_000

export function parseRateLimitInput(
  raw: string,
): { valid: true; value: number } | { valid: false; error: string } {
  const trimmed = raw.trim()
  if (trimmed === '') return { valid: true, value: 0 }
  const num = Number(trimmed)
  if (
    !Number.isFinite(num) ||
    !Number.isInteger(num) ||
    num < 0 ||
    num > MAX_KEY_RATE_LIMIT
  ) {
    return {
      valid: false,
      error: 'Requests per minute must be a whole number between 0 and 1,000,000.',
    }
  }
  return { valid: true, value: num }
}

export function formatKeyRateLimit(limit?: number | null): string {
  return typeof limit === 'number' && limit > 0
    ? `${limit.toLocaleString()}/min`
    : 'unlimited'
}
