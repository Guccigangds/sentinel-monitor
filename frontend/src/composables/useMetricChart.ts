import { useLiveQuery } from './useLiveQuery'
import { api, type MetricQuery } from '@/services/api'
import { useTimeRangeStore } from '@/stores/timeRange'
import type { QueryResult } from '@/types/api'
import { toChartSeries, type ChartSeries } from '@/utils/chart'

/** Long ranges change slowly, so refresh them less often. */
export function refreshInterval(rangeMinutes: number): number {
  return Math.min(Math.max(5_000, (rangeMinutes * 60_000) / 360), 300_000)
}

export interface ChartQuery extends Omit<MetricQuery, 'start' | 'end'> {
  /** Names the series; by default host and attributes do. */
  name?: string
}

/** Runs one or more queries over the global time range as a single chart. */
export function useMetricChart(queries: () => ChartQuery[]) {
  const range = useTimeRangeStore()
  return useLiveQuery(
    async (signal) => {
      const r = range.resolve()
      const wanted = queries()
      const results = await Promise.all(wanted.map((q) => api.query({ ...q, ...r }, signal)))
      return merge(
        results,
        wanted.map((q) => q.name),
      )
    },
    {
      key: () => [range.key, JSON.stringify(queries())].join(),
      topics: ['metrics'],
      minInterval: () => refreshInterval(range.minutes),
    },
  )
}

export function merge(results: QueryResult[], names: (string | undefined)[]) {
  const first = results[0]
  const series: ChartSeries[] = results.flatMap((r, i) =>
    toChartSeries(r).map((s) => ({ ...s, name: names[i] ?? s.name })),
  )
  return {
    series,
    unit: first?.unit ?? '',
    stepSeconds: first?.step_seconds ?? 60,
    start: first?.start ?? '',
    end: first?.end ?? '',
    results,
  }
}
