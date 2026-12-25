import type { AlertEvent, Severity } from '@/types/api'
import { formatDateTime } from './format'

export interface TimelineRow {
  key: string
  rule: string
  host: string
  bars: { id: string; left: number; width: number; severity: Severity; label: string }[]
}

/** Places events on a percentage scale, one row per rule and host. */
export function timelineRows(events: AlertEvent[], start: Date, end: Date): TimelineRow[] {
  const from = start.getTime()
  const span = end.getTime() - from
  const at = (t: number) => Math.min(100, Math.max(0, ((t - from) / span) * 100))
  const rows = new Map<string, TimelineRow>()
  for (const e of events) {
    const key = `${e.rule_name}\u0000${e.host_id}`
    const row = rows.get(key) ?? { key, rule: e.rule_name, host: e.host_name, bars: [] }
    const left = at(Date.parse(e.started_at))
    const right = e.resolved_at ? at(Date.parse(e.resolved_at)) : 100
    row.bars.push({
      id: e.id,
      left,
      width: Math.max(0, right - left),
      severity: e.severity,
      label: `${e.severity}: ${formatDateTime(e.started_at)} – ${e.resolved_at ? formatDateTime(e.resolved_at) : 'still firing'}`,
    })
    rows.set(key, row)
  }
  return [...rows.values()]
}
