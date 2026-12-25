import { createRouter, createWebHistory, type RouteRecordRaw, type RouterHistory } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

declare module 'vue-router' {
  interface RouteMeta {
    title: string
    public?: boolean
    /** Set on pages whose data does not depend on the global time range. */
    noTimeRange?: boolean
  }
}

export const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'login',
    component: () => import('@/pages/LoginPage.vue'),
    meta: { title: 'Sign in', public: true },
  },
  {
    path: '/setup',
    name: 'setup',
    component: () => import('@/pages/SetupPage.vue'),
    meta: { title: 'Setup', public: true },
  },
  {
    path: '/',
    component: () => import('@/layouts/AppLayout.vue'),
    meta: { title: '' },
    children: [
      { path: '', redirect: { name: 'dashboard' } },
      {
        path: 'dashboard',
        name: 'dashboard',
        component: () => import('@/pages/DashboardPage.vue'),
        meta: { title: 'Overview' },
      },
      {
        path: 'hosts',
        name: 'hosts',
        component: () => import('@/pages/HostsPage.vue'),
        meta: { title: 'Hosts', noTimeRange: true },
      },
      {
        path: 'hosts/:id',
        name: 'host',
        component: () => import('@/pages/HostDetailPage.vue'),
        meta: { title: 'Host' },
      },
      {
        path: 'metrics',
        name: 'metrics',
        component: () => import('@/pages/MetricsPage.vue'),
        meta: { title: 'Metrics' },
      },
      { path: 'alerts', name: 'alerts', component: () => import('@/pages/AlertsPage.vue'), meta: { title: 'Alerts' } },
      {
        path: 'alerts/rules',
        name: 'alert-rules',
        component: () => import('@/pages/AlertRulesPage.vue'),
        meta: { title: 'Alert rules', noTimeRange: true },
      },
      {
        path: 'settings',
        name: 'settings',
        component: () => import('@/pages/SettingsPage.vue'),
        meta: { title: 'Settings', noTimeRange: true },
      },
      {
        path: ':path(.*)*',
        name: 'not-found',
        component: () => import('@/pages/NotFoundPage.vue'),
        meta: { title: 'Not found', noTimeRange: true },
      },
    ],
  },
]

/** Only local paths are followed after login, never another site. */
export function safeNext(next: unknown): string {
  return typeof next === 'string' && /^\/(?![/\\])/.test(next) ? next : '/dashboard'
}

export function createAppRouter(history: RouterHistory = createWebHistory()) {
  const router = createRouter({ history, routes })
  router.beforeEach(async (to) => {
    const auth = useAuthStore()
    try {
      await auth.init()
    } catch {
      // The login page explains that the server cannot be reached.
      return to.name === 'login' ? true : { name: 'login', query: { next: to.fullPath } }
    }
    if (auth.setupRequired) return to.name === 'setup' ? true : { name: 'setup' }
    if (to.name === 'setup') return { name: auth.user ? 'dashboard' : 'login' }
    if (auth.user && to.name === 'login') return safeNext(to.query.next)
    if (!auth.user && !to.meta.public) return { name: 'login', query: { next: to.fullPath } }
    return true
  })
  router.afterEach((to) => {
    document.title = to.meta.title ? `${to.meta.title} · Sentinel` : 'Sentinel Observability'
  })
  return router
}
