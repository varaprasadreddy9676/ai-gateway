import { createRootRoute, createRoute, createRouter, lazyRouteComponent } from '@tanstack/react-router'
import { ConsoleLayout } from './ui/Shell'

const root = createRootRoute({ component: ConsoleLayout })
const screens = () => import('./ui/Console')
const extended = () => import('./ui/ConsoleExtended')
const index = createRoute({ getParentRoute: () => root, path: '/', component: lazyRouteComponent(extended, 'OverviewExtendedPage') })
const accounts = createRoute({ getParentRoute: () => root, path: '/accounts', component: lazyRouteComponent(screens, 'AccountsPage') })
const accountDetail = createRoute({ getParentRoute: () => root, path: '/accounts/$accountId', component: lazyRouteComponent(extended, 'AccountDetailPage') })
const profiles = createRoute({ getParentRoute: () => root, path: '/profiles', component: lazyRouteComponent(screens, 'ProfilesPage') })
const playground = createRoute({ getParentRoute: () => root, path: '/playground', validateSearch: (search: Record<string, unknown>) => ({ profile: typeof search.profile === 'string' ? search.profile : undefined }), component: lazyRouteComponent(screens, 'PlaygroundPage') })
const services = createRoute({ getParentRoute: () => root, path: '/services', component: lazyRouteComponent(screens, 'ServicesPage') })
const applications = createRoute({ getParentRoute: () => root, path: '/applications', component: lazyRouteComponent(extended, 'ApplicationsExtendedPage') })
const usage = createRoute({ getParentRoute: () => root, path: '/usage', component: lazyRouteComponent(extended, 'UsageExtendedPage') })
const activity = createRoute({ getParentRoute: () => root, path: '/activity', component: lazyRouteComponent(extended, 'ActivityExtendedPage') })
const settings = createRoute({ getParentRoute: () => root, path: '/settings', component: lazyRouteComponent(extended, 'SettingsExtendedPage') })
const setup = createRoute({ getParentRoute: () => root, path: '/setup', component: lazyRouteComponent(extended, 'SetupWizardPage') })
const showcase = createRoute({ getParentRoute: () => root, path: '/showcase', component: lazyRouteComponent(screens, 'ShowcasePage') })
export const router = createRouter({ routeTree: root.addChildren([index, accounts, accountDetail, profiles, applications, playground, activity, usage, services, settings, setup, showcase]), basepath: '/console' })
declare module '@tanstack/react-router' { interface Register { router: typeof router } }
