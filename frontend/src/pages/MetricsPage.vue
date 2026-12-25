<script setup lang="ts">
import Column from 'primevue/column'
import DataTable from 'primevue/datatable'
import Select from 'primevue/select'
import Skeleton from 'primevue/skeleton'
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import HostSelect from '@/components/common/HostSelect.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import MetricChart from '@/components/metrics/MetricChart.vue'
import { useCatalogStore } from '@/stores/catalog'
import type { Aggregation, GroupBy, QueryResult } from '@/types/api'
import { seriesName } from '@/utils/chart'
import { formatValue } from '@/utils/format'

const catalog = useCatalogStore()
const catalogError = ref<unknown>(null)
const metric = ref('system.cpu.utilization')
const host = ref<string | null>(null)
const agg = ref<Aggregation>('avg')
const groupBy = ref<GroupBy>('host')
const result = shallowRef<QueryResult | null>(null)

async function load() {
  catalogError.value = null
  try {
    await catalog.load()
  } catch (e) {
    catalogError.value = e
  }
}
onMounted(load)

const definition = computed(() => catalog.find(metric.value))
const metrics = computed(() => catalog.metrics.filter((m) => !m.alert_only))
const GAUGE: { label: string; value: Aggregation }[] = [
  { label: 'Average', value: 'avg' },
  { label: 'Minimum', value: 'min' },
  { label: 'Maximum', value: 'max' },
  { label: 'Sum', value: 'sum' },
]
const aggregations = computed(() =>
  definition.value?.type === 'counter' ? [{ label: 'Rate per second', value: 'rate' }] : GAUGE,
)
watch(definition, (d) => {
  if (d?.type === 'counter') agg.value = 'rate'
  else if (agg.value === 'rate') agg.value = 'avg'
})
const GROUPS = [
  { label: 'One line per host', value: 'host' },
  { label: 'Every series', value: 'series' },
  { label: 'All combined', value: 'none' },
]
function effectiveAggregation(): Aggregation {
  if (definition.value?.type === 'counter') return 'rate'
  return agg.value === 'rate' ? 'avg' : agg.value
}
const query = computed(() => ({
  metric: metric.value,
  hostId: host.value,
  agg: effectiveAggregation(),
  groupBy: groupBy.value,
}))
const rows = computed(() =>
  (result.value?.series ?? []).map((s, i) => ({ key: i, name: seriesName(s, 'All hosts'), ...s.stats })),
)
const unit = computed(() => result.value?.unit ?? '')
const STATS = [
  { field: 'current', header: 'Current' },
  { field: 'min', header: 'Minimum' },
  { field: 'max', header: 'Maximum' },
  { field: 'avg', header: 'Average' },
] as const
</script>

<template>
  <StateMessage v-if="catalogError" class="panel" :error="catalogError" @retry="load" />
  <Skeleton v-else-if="!definition" height="24rem" />
  <div v-else class="flex flex-col gap-3">
    <div class="panel flex flex-wrap items-end gap-3 p-3">
      <div class="min-w-64 flex-1">
        <label class="field-label" for="metric">Metric</label>
        <Select
          v-model="metric"
          input-id="metric"
          :options="metrics"
          option-label="name"
          option-value="name"
          filter
          fluid
        >
          <template #option="{ option }">
            <div>
              <div>{{ option.name }}</div>
              <div class="text-ink-3">{{ option.description }}</div>
            </div>
          </template>
        </Select>
      </div>
      <div class="min-w-44">
        <label class="field-label" for="metric-host">Host</label>
        <HostSelect v-model="host" input-id="metric-host" fluid />
      </div>
      <div class="min-w-36">
        <label class="field-label" for="aggregation">Aggregation</label>
        <Select
          v-model="agg"
          input-id="aggregation"
          :options="aggregations"
          option-label="label"
          option-value="value"
          fluid
        />
      </div>
      <div class="min-w-44">
        <label class="field-label" for="grouping">Grouping</label>
        <Select
          v-model="groupBy"
          input-id="grouping"
          :options="GROUPS"
          option-label="label"
          option-value="value"
          fluid
        />
      </div>
    </div>
    <MetricChart :query="query" :title="definition.description" @result="result = $event" />
    <PanelCard title="Summary" hint="Computed from the plotted points">
      <DataTable
        :value="rows"
        data-key="key"
        size="small"
        scrollable
        scroll-height="20rem"
        :pt="{ table: { 'aria-label': 'Series summary' } }"
      >
        <template #empty><span class="text-ink-3">Nothing to summarize.</span></template>
        <Column field="name" header="Series" sortable />
        <Column v-for="s in STATS" :key="s.field" :field="s.field" :header="s.header" sortable>
          <template #body="{ data }"
            ><span class="tabular-nums">{{ formatValue(data[s.field], unit) }}</span></template
          >
        </Column>
      </DataTable>
    </PanelCard>
  </div>
</template>
