<script setup lang="ts">
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { computed } from 'vue'
import VChart from 'vue-echarts'
import { useUiStore } from '@/stores/ui'
import { chartOption, type ChartSeries } from '@/utils/chart'

use([LineChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

const props = defineProps<{
  series: ChartSeries[]
  unit: string
  stepSeconds: number
  start: string
  end: string
  step?: boolean
  label: string
}>()
const ui = useUiStore()
const option = computed(() => chartOption({ ...props, dark: ui.dark }))
</script>

<template>
  <VChart :option="option" :update-options="{ notMerge: true }" autoresize role="img" :aria-label="label" />
</template>
