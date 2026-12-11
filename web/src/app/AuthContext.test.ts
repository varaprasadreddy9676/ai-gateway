import { describe, expect, it } from 'vitest'
import { buildAuthState } from './AuthContext'

describe('buildAuthState', () => {
  it('denies everything when unauthenticated', () => {
    const state = buildAuthState(null)
    expect(state.isAdmin).toBe(false)
    expect(state.canManageAccounts).toBe(false)
    expect(state.canManageBudgets).toBe(false)
    expect(state.canAccessApp('app-1')).toBe(false)
  })

  it('keeps viewer strictly read-only', () => {
    const state = buildAuthState({
      subject: 'v1',
      email: 'viewer@example.com',
      name: 'Viewer',
      role: 'viewer',
      auth_method: 'oidc',
    })
    expect(state.isViewer).toBe(true)
    expect(state.canManageAccounts).toBe(false)
    expect(state.canManageApps).toBe(false)
    expect(state.canManageProfiles).toBe(false)
    expect(state.canManageBudgets).toBe(false)
    expect(state.canManageSettings).toBe(false)
    expect(state.canAccessApp('app-1')).toBe(true)
  })

  it('allows operator writes except budgets and settings', () => {
    const state = buildAuthState({
      subject: 'o1',
      email: 'op@example.com',
      name: 'Operator',
      role: 'operator',
      auth_method: 'oidc',
    })
    expect(state.isOperator).toBe(true)
    expect(state.canManageAccounts).toBe(true)
    expect(state.canManageApps).toBe(true)
    expect(state.canManageBudgets).toBe(false)
    expect(state.canManageSettings).toBe(false)
  })

  it('scopes app-owner to assigned apps', () => {
    const state = buildAuthState({
      subject: 'own1',
      email: 'owner@example.com',
      name: 'Owner',
      role: 'app-owner',
      app_ids: ['app-1'],
      auth_method: 'oidc',
    })
    expect(state.isAppOwner).toBe(true)
    expect(state.canAccessApp('app-1')).toBe(true)
    expect(state.canAccessApp('app-2')).toBe(false)
    expect(state.canManageAccounts).toBe(false)
  })
})
