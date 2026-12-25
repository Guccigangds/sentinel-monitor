import type { EChartsOption } from 'echarts'
import type { Point, QueryResult, Series } from '@/types/api'
import { attributesLabel, formatValue } from './format'

export interface ChartSeries {
  name: string
  points: Point[]
}

// Fixed order, never cycled. Checked for colour-vision deficiency on both
// panel surfaces, which is why the two modes use different steps.
export const PALETTE = {
  dark: ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23', '#9887ef', '#eb6263'],
  light: ['#257de0', '#f47230', '#00b894', '#f2a600', '#ee7fac', '#008a17', '#6a4ce2', '#ec4647'],
}
export const MAX_SERIES = PALETTE.dark.length

export function seriesName(s: Series, metric: string): string {
  return [s.host_name, attributesLabel(s.attributes)].filter(Boolean).join(' · ') || metric
}

export function toChartSeries(r: QueryResult): ChartSeries[] {
  return r.series.map((s) => ({ name: seriesName(s, r.metric), points: s.points }))
}

type Datum = [number, number | null]

/** Inserts a break where samples are missing: a gap must not look like data. */
export function withGaps(points: Point[], stepSeconds: number): Datum[] {
  const limit = stepSeconds * 2.5 * 1000
  const out: Datum[] = []
  let previous: number | null = null
  for (const p of points) {
    const t = Date.parse(p.t)
    if (previous !== null && t - previous > limit) out.push([previous + stepSeconds * 1000, null])
    out.push([t, p.v])
    previous = t
  }
  return out
}

export interface ChartInput {
  series: ChartSeries[]
  unit: string
  stepSeconds: number
  start: string
  end: string
  dark: boolean
  /** Draw as steps, for values that hold for a whole bucket. */
  step?: boolean
}

interface TooltipItem {
  seriesName: string
  color: string
  value: [number, number | null]
}

/** Built with textContent because host and device names are untrusted input. */
export function tooltipElement(items: TooltipItem[], unit: string): HTMLElement {
  const root = document.createElement('div')
  const time = document.createElement('div')
  time.textContent = items[0] ? new Date(items[0].value[0]).toLocaleString() : ''
  time.style.cssText = 'margin-bottom:4px;opacity:.75'
  root.append(time)
  for (const item of items) {
    if (item.value[1] === null) continue
    const row = document.createElement('div')
    row.style.cssText = 'display:flex;align-items:center;gap:8px;line-height:1.6'
    const key = document.createElement('span')
    key.style.cssText = `width:12px;height:2px;flex:none;background:${item.color}`
    const value = document.createElement('strong')
    value.textContent = formatValue(item.value[1], unit)
    const name = document.createElement('span')
    name.textContent = item.seriesName
    name.style.cssText = 'opacity:.75;max-width:280px;overflow:hidden;text-overflow:ellipsis'
    row.append(key, value, name)
    root.append(row)
  }
  return root
}

/** Axis steps that read well: quarters for percent, powers of two for bytes. */
export function axisInterval(unit: string, max: number): number | undefined {
  if (unit === '%') return 25
  if (!unit.startsWith('By') || max <= 0) return undefined
  return 2 ** Math.ceil(Math.log2(max / 4))
}

export function chartOption(c: ChartInput): EChartsOption {
  const ink = c.dark ? '#a5abb5' : '#555b66'
  const line = c.dark ? '#2a2d33' : '#dfe1e5'
  const shown = c.series.slice(0, MAX_SERIES)
  const top = Math.max(0, ...shown.map((s) => s.points.reduce((m, p) => Math.max(m, p.v), 0)))
  const interval = axisInterval(c.unit, top)
  return {
    animation: false,
    color: c.dark ? PALETTE.dark : PALETTE.light,
    grid: { left: 8, right: 12, top: 10, bottom: shown.length > 1 ? 34 : 4, containLabel: true },
    legend: {
      show: shown.length > 1,
      type: 'scroll',
      bottom: 0,
      left: 0,
      icon: 'roundRect',
      itemWidth: 12,
      itemHeight: 3,
      textStyle: { color: ink, fontSize: 11 },
      pageTextStyle: { color: ink },
      pageIconColor: ink,
      pageIconInactiveColor: line,
    },
    tooltip: {
      trigger: 'axis',
      confine: true,
      backgroundColor: c.dark ? '#1f2227' : '#ffffff',
      borderColor: line,
      padding: 8,
      textStyle: { color: c.dark ? '#eceef1' : '#191b1f', fontSize: 12 },
      axisPointer: { type: 'line', lineStyle: { color: ink, type: 'solid', width: 1 } },
      formatter: (p) => tooltipElement(p as unknown as TooltipItem[], c.unit),
    },
    xAxis: {
      type: 'time',
      min: Date.parse(c.start),
      max: Date.parse(c.end),
      axisLine: { lineStyle: { color: line } },
      axisTick: { show: false },
      axisLabel: { color: ink, fontSize: 11, hideOverlap: true },
      splitLine: { show: false },
    },
    yAxis: {
      type: 'value',
      min: 0,
      max: c.unit === '%' ? 100 : interval && Math.ceil(top / interval) * interval,
      minInterval: c.unit === 'hosts' ? 1 : undefined,
      interval,
      splitNumber: 4,
      axisLabel: {
        color: ink,
        fontSize: 11,
        formatter: (v: number) => (c.unit === '%' ? `${v}%` : c.unit === 'hosts' ? String(v) : formatValue(v, c.unit)),
      },
      splitLine: { lineStyle: { color: line } },
    },
    series: shown.map((s, i) => ({
      type: 'line',
      z: 2 + shown.length - i, // where lines coincide, the first one shows
      name: s.name,
      data: withGaps(s.points, c.stepSeconds),
      showSymbol: s.points.length === 1,
      symbolSize: 8,
      step: c.step ? 'end' : undefined,
      connectNulls: false,
      lineStyle: { width: 2 },
      areaStyle: shown.length === 1 ? { opacity: 0.1 } : undefined,
      emphasis: { disabled: true },
    })),
  }
}
