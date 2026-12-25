<script setup lang="ts">
import { computed } from 'vue'
import type { ChartSeries } from '@/utils/chart'
import { formatDateTime, formatValue, NO_DATA } from '@/utils/format'

// The accessible equivalent of a chart.
const MAX_ROWS = 200
const props = defineProps<{ series: ChartSeries[]; unit: string; label: string }>()
const rows = computed(() => {
  const byTime = new Map<string, (number | undefined)[]>()
  props.series.forEach((s, i) => {
    for (const p of s.points) {
      const row = byTime.get(p.t) ?? []
      row[i] = p.v
      byTime.set(p.t, row)
    }
  })
  return [...byTime.entries()].sort((a, b) => b[0].localeCompare(a[0])).slice(0, MAX_ROWS)
})
const show = (v: number | undefined) =>
  v === undefined ? NO_DATA : props.unit === 'hosts' ? String(v) : formatValue(v, props.unit)
</script>

<template>
  <div class="h-full overflow-auto" tabindex="0" role="region" :aria-label="label">
    <table class="w-full text-left tabular-nums">
      <thead class="sticky top-0 bg-panel text-ink-2">
        <tr>
          <th scope="col" class="py-1 pr-3 font-medium">Time</th>
          <th v-for="s in series" :key="s.name" scope="col" class="py-1 pr-3 text-right font-medium">{{ s.name }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="[time, values] in rows" :key="time" class="border-t border-line">
          <td class="py-1 pr-3 whitespace-nowrap">{{ formatDateTime(time) }}</td>
          <td v-for="(s, i) in series" :key="s.name" class="py-1 pr-3 text-right">{{ show(values[i]) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
