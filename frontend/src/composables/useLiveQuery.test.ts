import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { useLiveStore } from '@/stores/live'
import { useLiveQuery, type LiveQuery } from './useLiveQuery'

beforeEach(() => setActivePinia(createPinia()))

function use<T>(fn: () => LiveQuery<T>) {
  let q!: LiveQuery<T>
  const w = mount(defineComponent({ setup: () => ((q = fn()), () => h('i')) }))
  return { q, w }
}

it('keeps earlier data when a refresh fails', async () => {
  const fetcher = vi.fn().mockResolvedValueOnce('a').mockRejectedValueOnce(new Error('x'))
  const { q } = use(() => useLiveQuery(fetcher, { topics: ['hosts'] }))
  expect(q.loading.value).toBe(true)
  await flushPromises()
  expect(q.data.value).toBe('a')
  useLiveStore().ticks.hosts++
  await flushPromises()
  expect(q.data.value).toBe('a')
  expect(q.error.value).toBeInstanceOf(Error)
})

it('ignores the answer to an outdated request', async () => {
  const resolvers: ((v: string) => void)[] = []
  const signals: AbortSignal[] = []
  const key = ref(1)
  const { q } = use(() =>
    useLiveQuery(
      (s) => {
        signals.push(s)
        return new Promise<string>((r) => resolvers.push(r))
      },
      { key: () => key.value },
    ),
  )
  key.value = 2
  await flushPromises()
  expect(signals[0]?.aborted).toBe(true)
  resolvers[1]?.('new')
  resolvers[0]?.('old')
  await flushPromises()
  expect(q.data.value).toBe('new')
})

it('does not lose a tick that arrives during a request', async () => {
  let release!: (v: number) => void
  const fetcher = vi.fn(() => new Promise<number>((r) => (release = r)))
  use(() => useLiveQuery(fetcher, { topics: ['alerts'] }))
  useLiveStore().ticks.alerts++
  await flushPromises()
  expect(fetcher).toHaveBeenCalledTimes(1)
  release(1)
  await flushPromises()
  expect(fetcher).toHaveBeenCalledTimes(2)
})

it('throttles, pauses in hidden tabs and stops after unmount', async () => {
  const fetcher = vi.fn().mockResolvedValue(1)
  const live = useLiveStore()
  use(() => useLiveQuery(fetcher, { topics: ['metrics'], minInterval: () => 60_000 }))
  await flushPromises()
  live.ticks.metrics++
  await flushPromises()
  expect(fetcher).toHaveBeenCalledTimes(1)

  const other = vi.fn().mockResolvedValue(1)
  const { w } = use(() => useLiveQuery(other, { topics: ['metrics'] }))
  await flushPromises()
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  live.ticks.metrics++
  await flushPromises()
  expect(other).toHaveBeenCalledTimes(1)
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(other).toHaveBeenCalledTimes(2)
  w.unmount()
  live.ticks.metrics++
  await flushPromises()
  expect(other).toHaveBeenCalledTimes(2)
})
