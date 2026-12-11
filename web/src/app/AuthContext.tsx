import { createContext, useContext } from 'react'
import type { AuthMe } from '../api'

export interface AuthState {
  identity: AuthMe | null
  role: string
  isAdmin: boolean
  isOperator: boolean
  isViewer: boolean
  isAppOwner: boolean
  canManageAccounts: boolean
  canManageApps: boolean
  canManageProfiles: boolean
  canManageBudgets: boolean
  canManageSettings: boolean
  canAccessApp: (appId: string) => boolean
}

const DEFAULT_AUTH: AuthState = {
  identity: null,
  role: 'admin',
  isAdmin: true,
  isOperator: false,
  isViewer: false,
  isAppOwner: false,
  canManageAccounts: true,
  canManageApps: true,
  canManageProfiles: true,
  canManageBudgets: true,
  canManageSettings: true,
  canAccessApp: () => true,
}

export const AuthContext = createContext<AuthState>(DEFAULT_AUTH)

export function buildAuthState(identity: AuthMe | null): AuthState {
  if (!identity) {
    return {
      identity: null,
      role: '',
      isAdmin: false,
      isOperator: false,
      isViewer: false,
      isAppOwner: false,
      canManageAccounts: false,
      canManageApps: false,
      canManageProfiles: false,
      canManageBudgets: false,
      canManageSettings: false,
      canAccessApp: () => false,
    }
  }
  const role = identity.role || ''
  const isAdmin = role === 'admin'
  const isOperator = role === 'operator'
  const isViewer = role === 'viewer'
  const isAppOwner = role === 'app-owner'
  const appIDs = identity.app_ids ?? []
  return {
    identity,
    role,
    isAdmin,
    isOperator,
    isViewer,
    isAppOwner,
    canManageAccounts: isAdmin || isOperator,
    canManageApps: isAdmin || isOperator,
    canManageProfiles: isAdmin || isOperator,
    canManageBudgets: isAdmin,
    canManageSettings: isAdmin,
    canAccessApp: (appId: string) => {
      if (isAdmin || isOperator || isViewer) return true
      if (isAppOwner) return appIDs.includes(appId)
      return false
    },
  }
}

export function useAuth(): AuthState {
  return useContext(AuthContext)
}
