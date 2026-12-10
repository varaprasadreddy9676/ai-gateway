import { createRootRoute, createRoute, createRouter, lazyRouteComponent, redirect } from '@tanstack/react-router'
import { ConsoleLayout } from './ui/Shell'

const root = createRootRoute({ component: ConsoleLayout, notFoundComponent: () => <div className="page-wrap not-found"><h1>Page not found</h1><p>This console route does not exist.</p><a className="button primary" href="/console/">Back to Overview</a></div> })
const screens = () => import('./ui/Console')
const extended = () => import('./ui/ConsoleExtended')
const index = createRoute({ getParentRoute: () => root, path: '/', component: lazyRouteComponent(extended, 'OverviewExtendedPage') })
const legacyOverview = createRoute({ getParentRoute: () => root, path: '/overview', beforeLoad: () => { throw redirect({ to: '/' }) } })
const accounts = createRoute({ getParentRoute: () => root, path: '/accounts', component: lazyRouteComponent(screens, 'AccountsPage') })
const accountDetail = createRoute({ getParentRoute: () => root, path: '/accounts/$accountId', component: lazyRouteComponent(extended, 'AccountDetailPage') })
const profiles = createRoute({ getParentRoute: () => root, path: '/profiles', component: lazyRouteComponent(screens, 'ProfilesPage') })
const playground = createRoute({ getParentRoute: () => root, path: '/playground', validateSearch: (search: Record<string, unknown>) => ({ profile: typeof search.profile === 'string' ? search.profile : undefined }), component: lazyRouteComponent(screens, 'PlaygroundPage') })
const services = createRoute({ getParentRoute: () => root, path: '/services', component: lazyRouteComponent(screens, 'ServicesPage') })
const applications = createRoute({ getParentRoute: () => root, path: '/applications', component: lazyRouteComponent(extended, 'ApplicationsExtendedPage') })
const usage = createRoute({ getParentRoute: () => root, path: '/usage', component: lazyRouteComponent(extended, 'UsageExtendedPage') })
const activity = createRoute({ getParentRoute: () => root, path: '/activity', component: lazyRouteComponent(extended, 'ActivityExtendedPage') })
const taskTrace = createRoute({ getParentRoute: () => root, path: '/activity/tasks/$taskId', component: lazyRouteComponent(extended, 'TaskTracePage') })
const settings = createRoute({ getParentRoute: () => root, path: '/settings', component: lazyRouteComponent(extended, 'SettingsExtendedPage') })
const setup = createRoute({ getParentRoute: () => root, path: '/setup', component: lazyRouteComponent(extended, 'SetupWizardPage') })
const showcase = createRoute({ getParentRoute: () => root, path: '/showcase', component: lazyRouteComponent(screens, 'ShowcasePage') })
export const router = createRouter({ routeTree: root.addChildren([index, legacyOverview, accounts, accountDetail, profiles, applications, playground, activity, taskTrace, usage, services, settings, setup, showcase]), basepath: '/console', defaultPreload: 'intent', defaultPendingMs: 0 })
// Warm both page chunks so switching pages never waits on a download.
void screens(); void extended()
declare module '@tanstack/react-router' { interface Register { router: typeof router } }
