import { createRootRoute, createRoute, createRouter, lazyRouteComponent } from '@tanstack/react-router'
import { ConsoleLayout } from './ui/Shell'

const root = createRootRoute({ component: ConsoleLayout })
const screens = () => import('./ui/Console')
const index = createRoute({ getParentRoute: () => root, path: '/', component: lazyRouteComponent(screens, 'OverviewPage') })
const accounts = createRoute({ getParentRoute: () => root, path: '/accounts', component: lazyRouteComponent(screens, 'AccountsPage') })
const profiles = createRoute({ getParentRoute: () => root, path: '/profiles', component: lazyRouteComponent(screens, 'ProfilesPage') })
const playground = createRoute({ getParentRoute: () => root, path: '/playground', validateSearch: (search: Record<string, unknown>) => ({ profile: typeof search.profile === 'string' ? search.profile : undefined }), component: lazyRouteComponent(screens, 'PlaygroundPage') })
const services = createRoute({ getParentRoute: () => root, path: '/services', component: lazyRouteComponent(screens, 'ServicesPage') })
const applications = createRoute({ getParentRoute: () => root, path: '/applications', component: lazyRouteComponent(screens, 'ApplicationsPage') })
const usage = createRoute({ getParentRoute: () => root, path: '/usage', component: lazyRouteComponent(screens, 'UsagePage') })
const activity = createRoute({ getParentRoute: () => root, path: '/activity', component: lazyRouteComponent(screens, 'ActivityPage') })
const settings = createRoute({ getParentRoute: () => root, path: '/settings', component: lazyRouteComponent(screens, 'SettingsPage') })
const showcase = createRoute({ getParentRoute: () => root, path: '/showcase', component: lazyRouteComponent(screens, 'ShowcasePage') })
export const router = createRouter({ routeTree: root.addChildren([index, accounts, profiles, applications, playground, activity, usage, services, settings, showcase]), basepath: '/console' })
declare module '@tanstack/react-router' { interface Register { router: typeof router } }
