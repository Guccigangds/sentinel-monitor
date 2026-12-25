import { describe, expect, it } from 'vitest'
import type { AlertEvent, LatestSample, QueryResult } from '@/types/api'
import { axisInterval, chartOption, MAX_SERIES, seriesName, toChartSeries, tooltipElement, withGaps } from './chart'
import { formatBytes, formatDuration, formatRelative, formatValue, inputUnit, NO_DATA } from './format'
import { emptyRule, fromRule, toInput, validateRule } from './ruleForm'
import { filesystems } from './snapshot'
import { timelineRows } from './timeline'

const T0 = Date.parse('2026-01-01T00:00:00Z')
const point = (s: number, v: number) => ({ t: new Date(T0 + s * 1000).toISOString(), v })

describe('formatting', () => {
  it('never shows a missing reading as zero', () => {
    expect(formatValue(null, '%')).toBe(NO_DATA)
    expect(formatValue(NaN, 'By')).toBe(NO_DATA)
    expect(formatValue(0, '%')).toBe('0.0%')
  })
  it.each([
    [0, '0 B'],
    [1023, '1023 B'],
    [1536, '1.5 KiB'],
    [500 * 1024 ** 3, '500 GiB'],
  ])('formats %d bytes', (v, want) => expect(formatBytes(v)).toBe(want))
  it.each([
    [5, '5s'],
    [90, '1m 30s'],
    [3600, '1h'],
    [90061, '1d 1h'],
  ])('formats %d seconds', (v, want) => expect(formatDuration(v)).toBe(want))
  it('formats relative times', () => {
    expect(formatRelative(null, T0)).toBe('Never')
    expect(formatRelative(new Date(T0).toISOString(), T0 + 500)).toBe('Just now')
    expect(formatRelative(new Date(T0).toISOString(), T0 + 125_000)).toBe('2m ago')
  })
})

describe('chart data', () => {
  it('breaks the line where samples are missing', () => {
    const data = withGaps([point(0, 1), point(10, 2), point(60, 3)], 10)
    expect(data.map((d) => d[1])).toEqual([1, 2, null, 3])
    expect(withGaps([point(0, 1), point(20, 2)], 10)).toHaveLength(2)
  })
  it('names series by host and attributes', () => {
    const s = {
      host_id: 'h',
      host_name: 'web',
      attributes: { cpu: '0' },
      points: [],
      stats: { current: 0, min: 0, max: 0, avg: 0 },
    }
    expect(seriesName(s, 'm')).toBe('web · 0')
    expect(seriesName({ ...s, host_name: '', attributes: {} }, 'm')).toBe('m')
    expect(toChartSeries({ metric: 'm', series: [s] } as unknown as QueryResult)[0]?.name).toBe('web · 0')
  })
  it('renders untrusted names as text', () => {
    const el = tooltipElement([{ seriesName: '<img src=x onerror=alert(1)>', color: 'red', value: [T0, 50] }], '%')
    expect(el.querySelector('img')).toBeNull()
    expect(el.textContent).toContain('50.0%')
  })
  it('uses readable axis steps', () => {
    expect(axisInterval('%', 97)).toBe(25)
    expect(axisInterval('By/s', 20_000)).toBe(8192)
    expect(axisInterval('By', 0)).toBeUndefined()
    expect(axisInterval('s', 5)).toBeUndefined()
  })
  it('caps the number of lines and fixes the percent scale', () => {
    const series = Array.from({ length: 12 }, (_, i) => ({ name: `s${i}`, points: [point(0, i)] }))
    const o = chartOption({ series, unit: '%', stepSeconds: 10, start: '', end: '', dark: true })
    expect(o.series).toHaveLength(MAX_SERIES)
    expect(o.yAxis).toMatchObject({ min: 0, max: 100, interval: 25 })
    const bytes = chartOption({
      series: [{ name: 's', points: [point(0, 18_000)] }],
      unit: 'By/s',
      stepSeconds: 10,
      start: '',
      end: '',
      dark: true,
    })
    expect(bytes.yAxis).toMatchObject({ max: 24_576, interval: 8192 })
  })
})

describe('rule form', () => {
  it('validates before sending', () => {
    expect(validateRule({ ...emptyRule(), name: 'x' }, '%')).toEqual({})
    const bad = validateRule({ ...emptyRule(), name: ' ', threshold: 101, window_minutes: 61 }, '%')
    expect(Object.keys(bad).sort()).toEqual(['evaluation_window_seconds', 'name', 'threshold'])
    expect(validateRule({ ...emptyRule(), name: 'x', threshold: 101 }, 's')).toEqual({})
  })
  it('converts units both ways', () => {
    const { factor } = inputUnit('By/s')
    const input = toInput({ ...emptyRule(), name: ' net ', threshold: 5, window_minutes: 1.5 }, factor)
    expect(input).toMatchObject({ name: 'net', threshold: 5 * 1024 * 1024, evaluation_window_seconds: 90 })
    const back = fromRule(
      { ...input, id: '', created_at: '', updated_at: '', firing_count: 0, pending_count: 0 },
      factor,
    )
    expect(back).toMatchObject({ threshold: 5, window_minutes: 1.5 })
  })
})

it('pivots filesystem samples, fullest first', () => {
  const s = (metric: string, mountpoint: string, value: number, state?: string) =>
    ({ metric, value, attributes: { mountpoint, ...(state && { state }) } }) as unknown as LatestSample
  const rows = filesystems([
    s('system.filesystem.utilization', '/', 10),
    s('system.filesystem.utilization', '/data', 90),
    s('system.filesystem.usage', '/', 5, 'used'),
    s('system.filesystem.usage', '/', 45, 'free'),
    { metric: 'system.memory.limit', value: 1, attributes: {} } as unknown as LatestSample,
  ])
  expect(rows.map((r) => r.mountpoint)).toEqual(['/data', '/'])
  expect(rows[1]).toMatchObject({ used: 5, free: 45, limit: null })
})

it('clips timeline bars to the visible range', () => {
  const e = (start: number, end: number | null) =>
    ({
      id: String(start),
      rule_name: 'r',
      host_id: 'h',
      severity: 'critical',
      started_at: new Date(T0 + start).toISOString(),
      resolved_at: end === null ? null : new Date(T0 + end).toISOString(),
    }) as AlertEvent
  const rows = timelineRows([e(-50, 50), e(75, null)], new Date(T0), new Date(T0 + 100))
  expect(rows).toHaveLength(1)
  expect(rows[0]?.bars.map((b) => [b.left, b.width])).toEqual([
    [0, 50],
    [75, 25],
  ])
})
