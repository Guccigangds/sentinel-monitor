import type { Attributes, Operator } from '@/types/api'

export const NO_DATA = '–'

const BINARY = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

export function formatBytes(value: number): string {
  let v = value
  let i = 0
  while (Math.abs(v) >= 1024 && i < BINARY.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 || v >= 100 ? 0 : 1)} ${BINARY[i]}`
}

export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds))
  if (s < 60) return `${s}s`
  const units: [number, string][] = [
    [86400, 'd'],
    [3600, 'h'],
    [60, 'm'],
    [1, 's'],
  ]
  const parts: string[] = []
  let rest = s
  for (const [size, label] of units) {
    const n = Math.floor(rest / size)
    if (n > 0) parts.push(`${n}${label}`)
    rest %= size
    if (parts.length === 2) break
  }
  return parts.join(' ')
}

/** Null means "no reading" and is never shown as zero. */
export function formatValue(value: number | null | undefined, unit: string): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return NO_DATA
  switch (unit) {
    case '%':
      return `${value.toFixed(1)}%`
    case 'By':
      return formatBytes(value)
    case 'By/s':
      return `${formatBytes(value)}/s`
    case 's':
      return formatDuration(value)
    default: {
      const label = unit.replace(/[{}]/g, '').replace('packet', 'packets').replace('error', 'errors')
      const n = value.toLocaleString('en-US', { maximumFractionDigits: Math.abs(value) < 10 ? 2 : 0 })
      return label ? `${n} ${label}` : n
    }
  }
}

export function formatRelative(iso: string | null, now: number): string {
  if (!iso) return 'Never'
  const s = Math.max(0, (now - Date.parse(iso)) / 1000)
  return s < 2 ? 'Just now' : `${s < 60 ? `${Math.floor(s)}s` : formatDuration(s).split(' ')[0]} ago`
}

export function formatDateTime(iso: string | null): string {
  return iso ? new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' }) : NO_DATA
}

export const OPERATORS: { value: Operator; symbol: string; label: string }[] = [
  { value: 'gt', symbol: '>', label: 'is above' },
  { value: 'gte', symbol: '≥', label: 'is at least' },
  { value: 'lt', symbol: '<', label: 'is below' },
  { value: 'lte', symbol: '≤', label: 'is at most' },
  { value: 'eq', symbol: '=', label: 'equals' },
]
export const operatorSymbol = (op: Operator) => OPERATORS.find((o) => o.value === op)?.symbol ?? op

export function attributesLabel(attributes: Attributes): string {
  return Object.values(attributes).join(' · ')
}

/** Thresholds are entered in a readable unit and stored in the metric's own. */
export function inputUnit(unit: string): { label: string; factor: number } {
  if (unit === 'By') return { label: 'GiB', factor: 1024 ** 3 }
  if (unit === 'By/s') return { label: 'MiB/s', factor: 1024 ** 2 }
  return { label: unit, factor: 1 }
}
