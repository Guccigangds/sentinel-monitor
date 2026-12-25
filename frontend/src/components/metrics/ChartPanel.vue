<script setup lang="ts">
import Button from 'primevue/button'
import Skeleton from 'primevue/skeleton'
import { computed, defineAsyncComponent, ref } from 'vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import { MAX_SERIES, type ChartSeries } from '@/utils/chart'
import SeriesTable from './SeriesTable.vue'

// ECharts is large; load it only when a chart is shown.
const TimeSeriesChart = defineAsyncComponent(() => import('./TimeSeriesChart.vue'))

export interface ChartData {
  series: ChartSeries[]
  unit: string
  stepSeconds: number
  start: string
  end: string
}
const props = defineProps<{
  title: string
  data: ChartData | null
  loading: boolean
  error?: unknown
  step?: boolean
  tall?: boolean
  emptyText?: string
}>()
defineEmits<{ retry: [] }>()

const asTable = ref(false)
const empty = computed(() => !props.data?.series.some((s) => s.points.length > 0))
const hint = computed(() => {
  const n = props.data?.series.length ?? 0
  return n > MAX_SERIES ? `First ${MAX_SERIES} of ${n} series charted; the table lists all` : undefined
})
</script>

<template>
  <PanelCard :title="title" :hint="hint">
    <template #actions>
      <slot name="actions" />
      <i
        v-if="error && data"
        v-tooltip.left="'The last refresh failed; showing earlier data'"
        class="pi pi-exclamation-triangle text-warn"
        role="img"
        aria-label="The last refresh failed; showing earlier data"
      />
      <Button
        v-tooltip.left="asTable ? 'Show chart' : 'Show table'"
        :icon="asTable ? 'pi pi-chart-line' : 'pi pi-table'"
        :aria-label="`${asTable ? 'Show chart' : 'Show table'}: ${title}`"
        severity="secondary"
        text
        size="small"
        :disabled="empty"
        @click="asTable = !asTable"
      />
    </template>
    <div :class="tall ? 'h-96' : 'h-56'">
      <Skeleton v-if="loading && !data" height="100%" />
      <StateMessage v-else-if="error && !data" :error="error" @retry="$emit('retry')" />
      <StateMessage
        v-else-if="empty || !data"
        icon="pi-chart-line"
        title="No samples in this time range"
        :text="emptyText ?? 'Choose a longer range, or check that agents are reporting.'"
      />
      <SeriesTable v-else-if="asTable" :series="data.series" :unit="data.unit" :label="title" />
      <TimeSeriesChart
        v-else
        v-bind="data"
        :step="step"
        :label="title"
        :class="['transition-opacity', { 'opacity-60': loading }]"
      />
    </div>
  </PanelCard>
</template>
