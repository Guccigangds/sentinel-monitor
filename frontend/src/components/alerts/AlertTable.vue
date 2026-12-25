<script setup lang="ts">
import Button from 'primevue/button'
import Column from 'primevue/column'
import DataTable, { type DataTablePageEvent } from 'primevue/datatable'
import Skeleton from 'primevue/skeleton'
import { computed, ref, watch } from 'vue'
import StateMessage from '@/components/common/StateMessage.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { useNow } from '@/composables/useNow'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useCatalogStore } from '@/stores/catalog'
import type { AlertEvent, Severity } from '@/types/api'
import { attributesLabel, formatDateTime, formatDuration, formatValue, operatorSymbol } from '@/utils/format'

const props = defineProps<{
  status?: 'firing' | 'resolved'
  severity?: Severity | ''
  hostId?: string | null
  /** Resolved at request time, so sliding ranges stay current. */
  range?: () => { start: Date; end: Date }
  rangeKey?: string
  pageSize?: number
}>()

const auth = useAuthStore()
const catalog = useCatalogStore()
void catalog.load().catch(() => {}) // only units depend on it
const now = useNow()
const page = ref(1)
const size = computed(() => props.pageSize ?? 25)
const filterKey = computed(() => [props.status, props.severity, props.hostId, props.rangeKey].join('|'))
watch(filterKey, () => (page.value = 1), { flush: 'sync' })

const { data, error, loading, reload } = useLiveQuery(
  (s) => {
    const r = props.range?.()
    return api.alertEvents(
      {
        status: props.status,
        severity: props.severity,
        host_id: props.hostId,
        start: r?.start.toISOString(),
        end: r?.end.toISOString(),
        page: page.value,
        page_size: size.value,
      },
      s,
    )
  },
  { key: () => `${filterKey.value}|${page.value}`, topics: ['alerts'] },
)
const { busy, run } = useAction()
const acknowledge = (e: AlertEvent) =>
  run(() => api.acknowledge(e.id), 'Alert acknowledged').then((ok) => void (ok && reload()))

const unit = (e: AlertEvent) => catalog.find(e.metric_name)?.unit ?? ''
const duration = (e: AlertEvent) =>
  formatDuration(((e.resolved_at ? Date.parse(e.resolved_at) : now.value) - Date.parse(e.started_at)) / 1000)
const REASONS: Record<string, string> = {
  rule_changed: 'Rule changed',
  rule_disabled: 'Rule disabled',
  rule_deleted: 'Rule deleted',
}
</script>

<template>
  <Skeleton v-if="loading && !data" height="6rem" />
  <StateMessage v-else-if="error && !data" :error="error" @retry="reload" />
  <DataTable
    v-else
    :value="data?.items ?? []"
    data-key="id"
    lazy
    size="small"
    scrollable
    :paginator="(data?.pagination.total ?? 0) > size"
    :first="(page - 1) * size"
    :rows="size"
    :total-records="data?.pagination.total ?? 0"
    :pt="{ table: { 'aria-label': 'Alerts' } }"
    @page="(e: DataTablePageEvent) => (page = e.page + 1)"
  >
    <template #empty>
      <StateMessage icon="pi-check-circle" :title="status === 'firing' ? 'Nothing is firing' : 'No alerts found'" />
    </template>
    <Column header="Severity">
      <template #body="{ data: e }: { data: AlertEvent }"><StatusBadge :value="e.severity" /></template>
    </Column>
    <Column header="Alert">
      <template #body="{ data: e }: { data: AlertEvent }">
        <div class="font-medium">{{ e.rule_name }}</div>
        <div class="text-ink-3">{{ e.metric_name }} {{ attributesLabel(e.attributes) }}</div>
      </template>
    </Column>
    <Column header="Host">
      <template #body="{ data: e }: { data: AlertEvent }">
        <RouterLink :to="{ name: 'host', params: { id: e.host_id } }" class="text-accent hover:underline">{{
          e.host_name
        }}</RouterLink>
      </template>
    </Column>
    <Column header="Last value">
      <template #body="{ data: e }: { data: AlertEvent }">
        <span class="whitespace-nowrap tabular-nums">
          {{ formatValue(e.observed_value, unit(e)) }}
          <span class="text-ink-3"
            >({{ operatorSymbol(e.condition_operator) }} {{ formatValue(e.threshold_value, unit(e)) }})</span
          >
        </span>
      </template>
    </Column>
    <Column header="Started">
      <template #body="{ data: e }: { data: AlertEvent }"
        ><span class="whitespace-nowrap">{{ formatDateTime(e.started_at) }}</span></template
      >
    </Column>
    <Column header="Duration">
      <template #body="{ data: e }: { data: AlertEvent }"
        ><span class="whitespace-nowrap">{{ duration(e) }}</span></template
      >
    </Column>
    <Column header="State">
      <template #body="{ data: e }: { data: AlertEvent }">
        <StatusBadge :value="e.status" />
        <div v-if="REASONS[e.resolution_reason]" class="text-ink-3">{{ REASONS[e.resolution_reason] }}</div>
        <div v-if="e.acknowledged_at" class="text-ink-3">
          Acknowledged{{ e.acknowledged_by ? ` by ${e.acknowledged_by}` : '' }}
        </div>
      </template>
    </Column>
    <Column v-if="auth.isAdmin && status !== 'resolved'" body-class="text-right">
      <template #body="{ data: e }: { data: AlertEvent }">
        <Button
          v-if="e.status === 'firing' && !e.acknowledged_at"
          label="Acknowledge"
          severity="secondary"
          size="small"
          :disabled="busy"
          @click="acknowledge(e)"
        />
      </template>
    </Column>
  </DataTable>
</template>
