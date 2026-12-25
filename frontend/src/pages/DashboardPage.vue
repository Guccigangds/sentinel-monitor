<script setup lang="ts">
import { computed } from 'vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import AvailabilityChart from '@/components/dashboard/AvailabilityChart.vue'
import SummaryTiles from '@/components/dashboard/SummaryTiles.vue'
import HostTable from '@/components/hosts/HostTable.vue'
import ChartPanel from '@/components/metrics/ChartPanel.vue'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { useMetricChart } from '@/composables/useMetricChart'
import { api } from '@/services/api'

const summary = useLiveQuery(api.summary, { topics: ['metrics', 'hosts', 'alerts'] })

const fleet = (metric: string) =>
  useMetricChart(() => [
    { metric, agg: 'avg', groupBy: 'none', name: 'Average' },
    { metric, agg: 'max', groupBy: 'none', name: 'Busiest host' },
  ])
const cpu = fleet('system.cpu.utilization')
const memory = fleet('system.memory.utilization')
const network = useMetricChart(() =>
  (['receive', 'transmit'] as const).map((direction) => ({
    metric: 'system.network.throughput',
    agg: 'sum' as const,
    groupBy: 'none' as const,
    attributes: { direction },
    name: direction === 'receive' ? 'Received' : 'Sent',
  })),
)
const charts = computed(() => [
  { title: 'CPU utilization', q: cpu },
  { title: 'Memory utilization', q: memory },
  { title: 'Network traffic', q: network },
])
</script>

<template>
  <div class="flex flex-col gap-3">
    <StateMessage
      v-if="summary.error.value && !summary.data.value"
      class="panel"
      :error="summary.error.value"
      @retry="summary.reload"
    />
    <SummaryTiles v-else :summary="summary.data.value" />
    <div class="grid gap-3 xl:grid-cols-2">
      <ChartPanel
        v-for="c in charts"
        :key="c.title"
        :title="c.title"
        :data="c.q.data.value"
        :loading="c.q.loading.value"
        :error="c.q.error.value"
        @retry="c.q.reload"
      />
      <AvailabilityChart />
    </div>
    <PanelCard title="Hosts"><HostTable :page-size="10" /></PanelCard>
  </div>
</template>
