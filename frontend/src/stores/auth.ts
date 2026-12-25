import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { api } from '@/services/api'
import { ApiError, setCsrfToken } from '@/services/http'
import type { Session, User } from '@/types/api'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const setupRequired = ref(false)
  let started: Promise<void> | null = null

  const isAdmin = computed(() => user.value?.role === 'admin')

  function apply(session: Session | null) {
    user.value = session?.user ?? null
    setCsrfToken(session?.csrf_token ?? '')
  }

  /** Restores the session once per page load. Rejects when the server is down. */
  function init(): Promise<void> {
    started ??= restore().catch((e: unknown) => {
      started = null // allow a retry
      throw e
    })
    return started
  }

  async function restore() {
    setupRequired.value = (await api.setupStatus()).setup_required
    if (setupRequired.value) return
    try {
      apply(await api.me())
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 401) throw e
      apply(null)
    }
  }

  async function login(email: string, password: string) {
    apply(await api.login(email, password))
  }

  async function setup(input: { setup_token: string; email: string; display_name: string; password: string }) {
    await api.setup(input)
    setupRequired.value = false
    await login(input.email, input.password)
  }

  async function logout() {
    try {
      await api.logout()
    } catch (e) {
      // An expired session is already logged out; anything else is not.
      if (!(e instanceof ApiError) || e.status !== 401) throw e
    }
    apply(null)
  }

  return { user, setupRequired, isAdmin, init, login, setup, logout, clear: () => apply(null) }
})
