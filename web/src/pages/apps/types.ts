import type { Account, Application, Usage } from '../../api'

export interface AdminAppKeyRecord {
  id: string
  prefix: string
  rate_limit_per_minute?: number
  created_at?: string | null
  last_used_at?: string | null
  revoked_at?: string | null
}

export interface ApplicationWithOptionalFields extends Application {
  allow_workspace_mounts?: boolean
}

export interface ParsedAppDetails {
  application?: ApplicationWithOptionalFields
  allowedAccounts: Account[]
  keys: AdminAppKeyRecord[]
  requestVolume7d?: Usage
  lastActivity: string | null
  budgetSpentUsd?: number
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined
}

export function parseAppDetails(raw: unknown): ParsedAppDetails {
  const root = asRecord(raw)
  if (!root) {
    return { allowedAccounts: [], keys: [], lastActivity: null }
  }

  const appObj = asRecord(root.application) as ApplicationWithOptionalFields | undefined
  const allowedRaw = Array.isArray(root.allowed_accounts) ? root.allowed_accounts : []
  const keysRaw = Array.isArray(root.keys)
    ? root.keys
    : Array.isArray(root.api_keys)
      ? root.api_keys
      : []

  const volumeObj = (asRecord(root.request_volume_7d) ?? asRecord(root.request_volume)) as
    | Usage
    | undefined
  const budgetSpentUsd =
    typeof root.budget_spent_usd === 'number' ? root.budget_spent_usd : undefined

  const lastActivity = typeof root.last_activity === 'string' ? root.last_activity : null

  return {
    application: appObj,
    allowedAccounts: allowedRaw as Account[],
    keys: keysRaw as AdminAppKeyRecord[],
    requestVolume7d: volumeObj,
    lastActivity,
    budgetSpentUsd,
  }
}
