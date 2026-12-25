import { afterEach, vi } from 'vitest'

// jsdom lacks these; PrimeVue only needs them to exist.
class NoopObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}
vi.stubGlobal('ResizeObserver', NoopObserver)
vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))

afterEach(() => {
  document.body.innerHTML = ''
  vi.useRealTimers()
})
