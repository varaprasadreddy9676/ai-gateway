import { createRootRoute, createRoute, createRouter, lazyRouteComponent, redirect } from '@tanstack/react-router'
import { Shell } from './app/Shell'
import type { ActivityTab } from './pages/ActivityPage'
import { NotFoundPage } from './pages/NotFoundPage'
import type { SystemTab } from './pages/SystemPage'

const loadHome = () => import('./pages/HomePage')
const loadAccounts = () => import('./pages/AccountsPage')
const loadAccountDetail = () => import('./pages/AccountDetailPage')
const loadApps = () => import('./pages/AppsPage')
const loadAppDetail = () => import('./pages/AppDetailPage')
const loadProfiles = () => import('./pages/ProfilesPage')
const loadPlayground = () => import('./pages/PlaygroundPage')
const loadActivity = () => import('./pages/ActivityPage')
const loadTaskDetail = () => import('./pages/TaskDetailPage')
const loadSystem = () => import('./pages/SystemPage')

const root = createRootRoute({
  component: Shell,
  notFoundComponent: NotFoundPage,
})

const indexRoute = createRoute({
  getParentRoute: () => root,
  path: '/',
  component: lazyRouteComponent(loadHome, 'HomePage'),
})

const loginRoute = createRoute({
  getParentRoute: () => root,
  path: '/login',
  component: () => null,
})

const accountsRoute = createRoute({
  getParentRoute: () => root,
  path: '/accounts',
  component: lazyRouteComponent(loadAccounts, 'AccountsPage'),
})

const accountDetailRoute = createRoute({
  getParentRoute: () => root,
  path: '/accounts/$accountId',
  component: lazyRouteComponent(loadAccountDetail, 'AccountDetailPage'),
})

const appsRoute = createRoute({
  getParentRoute: () => root,
  path: '/apps',
  component: lazyRouteComponent(loadApps, 'AppsPage'),
})

function parseAppDetailTab(raw: unknown): 'quickstart' | 'keys' | 'access' | 'activity' | 'webhooks' | 'settings' | undefined {
  return raw === 'quickstart' || raw === 'keys' || raw === 'access' || raw === 'activity' || raw === 'webhooks' || raw === 'settings'
    ? raw
    : undefined
}

const appDetailRoute = createRoute({
  getParentRoute: () => root,
  path: '/apps/$appId',
  validateSearch: (search: Record<string, unknown>) => ({
    tab: parseAppDetailTab(search.tab),
  }),
  component: lazyRouteComponent(loadAppDetail, 'AppDetailPage'),
})

const profilesRoute = createRoute({
  getParentRoute: () => root,
  path: '/profiles',
  component: lazyRouteComponent(loadProfiles, 'ProfilesPage'),
})

const playgroundRoute = createRoute({
  getParentRoute: () => root,
  path: '/playground',
  validateSearch: (search: Record<string, unknown>): { profile?: string } => ({
    profile: typeof search.profile === 'string' ? search.profile : undefined,
  }),
  component: lazyRouteComponent(loadPlayground, 'PlaygroundPage'),
})

function parseActivityTab(raw: unknown): ActivityTab {
  return raw === 'tasks' || raw === 'usage' ? raw : 'requests'
}

const activityRoute = createRoute({
  getParentRoute: () => root,
  path: '/activity',
  validateSearch: (search: Record<string, unknown>): { tab?: ActivityTab } => ({
    tab: parseActivityTab(search.tab),
  }),
  component: lazyRouteComponent(loadActivity, 'ActivityPage'),
})

const taskDetailRoute = createRoute({
  getParentRoute: () => root,
  path: '/activity/tasks/$taskId',
  component: lazyRouteComponent(loadTaskDetail, 'TaskDetailPage'),
})

function parseSystemTab(raw: unknown): SystemTab {
  return raw === 'sessions' ||
    raw === 'logs' ||
    raw === 'observability' ||
    raw === 'audit' ||
    raw === 'settings' ||
    raw === 'setup'
    ? raw
    : 'services'
}

const systemRoute = createRoute({
  getParentRoute: () => root,
  path: '/system',
  validateSearch: (search: Record<string, unknown>): { tab?: SystemTab } => ({
    tab: parseSystemTab(search.tab),
  }),
  component: lazyRouteComponent(loadSystem, 'SystemPage'),
})

// Legacy route redirects
const legacyOverviewRoute = createRoute({
  getParentRoute: () => root,
  path: '/overview',
  beforeLoad: () => {
    throw redirect({ to: '/' })
  },
})

const legacyApplicationsRoute = createRoute({
  getParentRoute: () => root,
  path: '/applications',
  beforeLoad: () => {
    throw redirect({ to: '/apps' })
  },
})

const legacyUsageRoute = createRoute({
  getParentRoute: () => root,
  path: '/usage',
  beforeLoad: () => {
    throw redirect({ to: '/activity', search: { tab: 'usage' } })
  },
})

const legacyServicesRoute = createRoute({
  getParentRoute: () => root,
  path: '/services',
  beforeLoad: () => {
    throw redirect({ to: '/system', search: { tab: 'services' } })
  },
})

const legacySettingsRoute = createRoute({
  getParentRoute: () => root,
  path: '/settings',
  beforeLoad: () => {
    throw redirect({ to: '/system', search: { tab: 'settings' } })
  },
})

const legacySetupRoute = createRoute({
  getParentRoute: () => root,
  path: '/setup',
  beforeLoad: () => {
    throw redirect({ to: '/system', search: { tab: 'setup' } })
  },
})

export const router = createRouter({
  routeTree: root.addChildren([
    indexRoute,
    loginRoute,
    accountsRoute,
    accountDetailRoute,
    appsRoute,
    appDetailRoute,
    profilesRoute,
    playgroundRoute,
    activityRoute,
    taskDetailRoute,
    systemRoute,
    legacyOverviewRoute,
    legacyApplicationsRoute,
    legacyUsageRoute,
    legacyServicesRoute,
    legacySettingsRoute,
    legacySetupRoute,
  ]),
  basepath: '/console',
  defaultPreload: 'intent',
  defaultPendingMs: 0,
})

// Warm all page chunks so route transitions stay instant.
void Promise.all([
  loadHome(),
  loadAccounts(),
  loadAccountDetail(),
  loadApps(),
  loadAppDetail(),
  loadProfiles(),
  loadPlayground(),
  loadActivity(),
  loadTaskDetail(),
  loadSystem(),
])

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}
