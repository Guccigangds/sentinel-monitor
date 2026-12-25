import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, expect, it } from 'vitest'
import { useTimeRangeStore } from './timeRange'

beforeEach(() => setActivePinia(createPinia()))

it('slides presets with the clock', () => {
  const r = useTimeRangeStore()
  const now = new Date('2026-01-01T12:00:00Z')
  expect(r.resolve(now).start.toISOString()).toBe('2026-01-01T11:00:00.000Z')
  r.preset = '24h'
  expect(r.resolve(now).start.toISOString()).toBe('2025-12-31T12:00:00.000Z')
})

it('validates custom ranges', () => {
  const r = useTimeRangeStore()
  const a = new Date('2026-01-01T00:00:00Z')
  expect(r.setCustom(a, null)).not.toBe('')
  expect(r.setCustom(a, a)).not.toBe('')
  expect(r.setCustom(a, new Date('2026-03-01T00:00:00Z'))).not.toBe('')
  expect(r.preset).toBe('1h')
  const b = new Date('2026-01-02T00:00:00Z')
  expect(r.setCustom(a, b)).toBe('')
  expect(r.resolve()).toEqual({ start: a, end: b })
  expect(r.minutes).toBe(1440)
})
