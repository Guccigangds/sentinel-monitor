import { flushPromises, mount, type ComponentMountingOptions } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import PrimeVue from 'primevue/config'
import ConfirmationService from 'primevue/confirmationservice'
import ToastService from 'primevue/toastservice'
import { vi } from 'vitest'
import type { Component } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { createAppRouter } from './router'
import { useAuthStore } from './stores/auth'
import type { Role } from './types/api'

export interface Call {
  method: string
  path: string
  query: URLSearchParams
  headers: Record<string, string>
  body: unknown
}
type Handler = (call: Call) => { status?: number; body?: unknown } | Promise<{ status?: number; body?: unknown }>

/** Replaces fetch with handlers keyed by "METHOD /path" and records calls. */
export function mockApi(handlers: Record<string, Handler>) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', async (input: string, init: RequestInit) => {
    const url = new URL(input, 'http://localhost')
    const call: Call = {
      method: init.method ?? 'GET',
      path: url.pathname.replace('/api/v1', ''),
      query: url.searchParams,
      headers: init.headers as Record<string, string>,
      body: typeof init.body === 'string' ? JSON.parse(init.body) : undefined,
    }
    calls.push(call)
    const handler = handlers[`${call.method} ${call.path}`]
    if (!handler) throw new Error(`unexpected request ${call.method} ${call.path}`)
    const { status = 200, body } = await handler(call)
    if (init.signal?.aborted) throw new DOMException('aborted', 'AbortError')
    return new Response(status === 204 ? null : JSON.stringify(body), { status })
  })
  return calls
}

export const apiError = (status: number, code: string, message: string, fields = {}) => ({
  status,
  body: { error: { code, message, fields, request_id: 'r1' } },
})

export async function mountWithApp<T extends Component>(
  component: T,
  options: ComponentMountingOptions<T> = {},
  role: Role = 'admin',
) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.user = { id: 'u1', email: 'a@example.com', display_name: 'Ada', role, created_at: '', last_login_at: null }
  vi.spyOn(auth, 'init').mockResolvedValue()
  const router = createAppRouter(createMemoryHistory())
  const wrapper = mount(component, {
    attachTo: document.body,
    ...options,
    global: {
      plugins: [pinia, router, PrimeVue, ToastService, ConfirmationService],
      directives: { tooltip: {} },
      ...options.global,
    },
  })
  await flushPromises()
  return { wrapper, router, auth }
}
