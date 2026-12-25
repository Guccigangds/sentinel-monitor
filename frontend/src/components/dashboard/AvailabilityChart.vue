<script setup lang="ts">
import { computed } from 'vue'
import ChartPanel from '@/components/metrics/ChartPanel.vue'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { refreshInterval } from '@/composables/useMetricChart'
import { api } from '@/services/api'
import { useTimeRangeStore } from '@/stores/timeRange'

const range = useTimeRangeStore()
const { data, error, loading, reload } = useLiveQuery((s) => api.availability(range.resolve(), s), {
  key: () => range.key,
  topics: ['metrics', 'hosts'],
  minInterval: () => refreshInterval(range.minutes),
})
const chart = computed(() => {
  const d = data.value
  if (!d) return null
  const any = d.points.some((p) => p.total > 0)
  return {
    unit: 'hosts',
    stepSeconds: d.step_seconds,
    start: d.start,
    end: d.end,
    series: any
      ? [
          { name: 'Reporting', points: d.points.map((p) => ({ t: p.t, v: p.reporting })) },
          { name: 'Registered', points: d.points.map((p) => ({ t: p.t, v: p.total })) },
        ]
      : [],
  }
})
</script>

<template>
  <ChartPanel title="Host availability" :data="chart" :loading="loading" :error="error" step @retry="reload" />
</template>
