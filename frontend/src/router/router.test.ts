import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'
import { apiError, mockApi } from '@/test-utils'
import { createAppRouter, safeNext } from './index'

beforeEach(() => setActivePinia(createPinia()))
const session = { user: { id: 'u', role: 'viewer' }, csrf_token: 't', expires_at: '' }

async function visit(path: string) {
  const router = createAppRouter(createMemoryHistory())
  await router.push(path)
  return router.currentRoute.value
}

it('sends strangers to the login page and remembers the target', async () => {
  mockApi({
    'GET /setup': () => ({ body: { setup_required: false } }),
    'GET /auth/me': () => apiError(401, 'unauthorized', ''),
  })
  const r = await visit('/hosts?x=1')
  expect(r.name).toBe('login')
  expect(r.query.next).toBe('/hosts?x=1')
})
it('forces setup on a fresh installation', async () => {
  mockApi({ 'GET /setup': () => ({ body: { setup_required: true } }) })
  expect((await visit('/dashboard')).name).toBe('setup')
})
it('lets a signed-in user through and closes login and setup', async () => {
  mockApi({ 'GET /setup': () => ({ body: { setup_required: false } }), 'GET /auth/me': () => ({ body: session }) })
  expect((await visit('/hosts')).name).toBe('hosts')
  setActivePinia(createPinia())
  expect((await visit('/login?next=/metrics')).name).toBe('metrics')
  setActivePinia(createPinia())
  expect((await visit('/setup')).name).toBe('dashboard')
})
it('shows the login page when the server is down', async () => {
  mockApi({ 'GET /setup': () => apiError(503, 'x', '') })
  expect((await visit('/dashboard')).name).toBe('login')
})
it.each([
  ['/hosts', '/hosts'],
  ['//evil.example', '/dashboard'],
  ['/\\evil.example', '/dashboard'],
  ['https://evil.example', '/dashboard'],
  [undefined, '/dashboard'],
])('safeNext(%s)', (input, want) => expect(safeNext(input)).toBe(want))
