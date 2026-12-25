import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, expect, it, vi } from 'vitest'
import { POLL_INTERVAL, useLiveStore } from './live'

class FakeEventSource extends EventTarget {
  static readonly CLOSED = 2
  static all: FakeEventSource[] = []
  readyState = 1
  onerror: (() => void) | null = null
  constructor(readonly url: string) {
    super()
    FakeEventSource.all.push(this)
  }
  emit(type: string) {
    this.dispatchEvent(new Event(type))
  }
  fail(closed: boolean) {
    this.readyState = closed ? 2 : 0
    this.onerror?.()
  }
  close() {
    this.readyState = 2
  }
}
const latest = () => FakeEventSource.all.at(-1) as FakeEventSource

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('EventSource', FakeEventSource)
  FakeEventSource.all = []
  setActivePinia(createPinia())
})

it('maps events to topics', () => {
  const live = useLiveStore()
  live.start()
  latest().emit('ready')
  expect(live.connected).toBe(true)
  const before = { ...live.ticks }
  latest().emit('host.status')
  latest().emit('alert.changed')
  expect(live.ticks).toEqual({ metrics: before.metrics, hosts: before.hosts + 1, alerts: before.alerts + 1 })
  vi.advanceTimersByTime(POLL_INTERVAL * 3)
  expect(live.ticks.metrics).toBe(before.metrics) // no polling while connected
  live.stop()
})

it('polls while the stream is down and catches up afterwards', () => {
  const live = useLiveStore()
  live.start()
  latest().emit('ready')
  latest().fail(false) // the browser retries this one itself
  expect(live.mode).toBe('polling')
  const n = live.ticks.metrics
  vi.advanceTimersByTime(POLL_INTERVAL * 2)
  expect(live.ticks.metrics).toBe(n + 2)
  expect(FakeEventSource.all).toHaveLength(1)
  latest().emit('ready')
  expect(live.ticks.metrics).toBe(n + 3)
  live.stop()
})

it('reopens a refused stream with growing delays and stops cleanly', () => {
  const live = useLiveStore()
  live.start()
  latest().fail(true)
  vi.advanceTimersByTime(5_000)
  expect(FakeEventSource.all).toHaveLength(2)
  latest().fail(true)
  vi.advanceTimersByTime(5_000)
  expect(FakeEventSource.all).toHaveLength(2)
  vi.advanceTimersByTime(5_000)
  expect(FakeEventSource.all).toHaveLength(3)
  latest().fail(true)
  live.stop()
  vi.advanceTimersByTime(600_000)
  expect(FakeEventSource.all).toHaveLength(3)
  live.start()
  expect(FakeEventSource.all).toHaveLength(4)
  live.stop()
})
