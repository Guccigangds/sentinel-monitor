<script setup lang="ts">
import Button from 'primevue/button'
import Column from 'primevue/column'
import DataTable, { type DataTablePageEvent, type DataTableSortEvent } from 'primevue/datatable'
import IconField from 'primevue/iconfield'
import InputIcon from 'primevue/inputicon'
import InputText from 'primevue/inputtext'
import Select from 'primevue/select'
import Skeleton from 'primevue/skeleton'
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import StateMessage from '@/components/common/StateMessage.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import UsageMeter from '@/components/common/UsageMeter.vue'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { useNow } from '@/composables/useNow'
import { api } from '@/services/api'
import type { Host } from '@/types/api'
import { formatDateTime, formatRelative } from '@/utils/format'

const props = defineProps<{ pageSize?: number }>()
defineSlots<{ actions(props: { host: Host }): unknown; toolbar(): unknown }>()

const query = reactive({ page: 1, page_size: props.pageSize ?? 25, sort: 'name', order: 'asc', status: '', search: '' })
const search = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
watch(search, (v) => {
  clearTimeout(timer)
  timer = setTimeout(() => Object.assign(query, { search: v.trim(), page: 1 }), 250)
})
onScopeDispose(() => clearTimeout(timer))

const { data, error, loading, reload } = useLiveQuery((signal) => api.hosts({ ...query }, signal), {
  key: () => JSON.stringify(query),
  topics: ['hosts', 'metrics', 'alerts'],
})
defineExpose({ reload })
const now = useNow()
const filtered = computed(() => query.search !== '' || query.status !== '')
const placeholder = Array.from({ length: 4 }, (_, i) => ({ id: String(i) })) as Host[]

const STATUSES = [
  { label: 'All statuses', value: '' },
  { label: 'Online', value: 'online' },
  { label: 'Offline', value: 'offline' },
  { label: 'Awaiting agent', value: 'pending' },
]
function onSort(e: DataTableSortEvent) {
  Object.assign(query, { sort: String(e.sortField), order: e.sortOrder === -1 ? 'desc' : 'asc', page: 1 })
}
function onPage(e: DataTablePageEvent) {
  Object.assign(query, { page: e.page + 1, page_size: e.rows })
}
</script>

<template>
  <div>
    <div class="flex flex-wrap items-center gap-2 pb-3">
      <IconField>
        <InputIcon class="pi pi-search" />
        <InputText v-model="search" placeholder="Search hosts" aria-label="Search hosts" size="small" maxlength="200" />
      </IconField>
      <Select
        v-model="query.status"
        :options="STATUSES"
        option-label="label"
        option-value="value"
        placeholder="All statuses"
        aria-label="Filter by status"
        size="small"
        @change="query.page = 1"
      />
      <div class="ml-auto flex gap-2"><slot name="toolbar" /></div>
    </div>
    <StateMessage v-if="error && !data" :error="error" @retry="reload" />
    <DataTable
      v-else
      :value="data ? data.items : placeholder"
      data-key="id"
      lazy
      size="small"
      scrollable
      :paginator="(data?.pagination.total ?? 0) > query.page_size"
      :first="(query.page - 1) * query.page_size"
      :rows="query.page_size"
      :total-records="data?.pagination.total ?? 0"
      :rows-per-page-options="[10, 25, 50, 100]"
      :sort-field="query.sort"
      :sort-order="query.order === 'desc' ? -1 : 1"
      :pt="{ table: { 'aria-label': 'Hosts', 'aria-busy': loading } }"
      @sort="onSort"
      @page="onPage"
    >
      <template #empty>
        <StateMessage v-if="filtered" icon="pi-search" title="No host matches these filters" />
        <StateMessage
          v-else
          icon="pi-server"
          title="No hosts yet"
          text="Add a host to receive a token, then start the Sentinel agent on that machine."
        />
      </template>
      <Column field="name" header="Host" sortable>
        <template #body="{ data: h }: { data: Host }">
          <Skeleton v-if="!data" />
          <div v-else>
            <RouterLink :to="{ name: 'host', params: { id: h.id } }" class="font-medium text-accent hover:underline">
              {{ h.display_name }}
            </RouterLink>
            <div v-if="h.hostname && h.hostname !== h.display_name" class="text-ink-3">{{ h.hostname }}</div>
          </div>
        </template>
      </Column>
      <Column field="operating_system" header="Operating system" sortable>
        <template #body="{ data: h }: { data: Host }">
          <Skeleton v-if="!data" />
          <span v-else>{{ [h.operating_system, h.platform_version].filter(Boolean).join(' ') || '–' }}</span>
        </template>
      </Column>
      <Column field="status" header="Status" sortable>
        <template #body="{ data: h }: { data: Host }">
          <Skeleton v-if="!data" />
          <div v-else class="flex flex-col">
            <StatusBadge :value="h.status" />
            <StatusBadge v-if="h.agent_status === 'revoked'" value="revoked" />
            <RouterLink
              v-if="h.firing_alerts > 0"
              :to="{ name: 'alerts', query: { host: h.id } }"
              class="whitespace-nowrap text-crit hover:underline"
            >
              <i class="pi pi-bell text-[0.85em]" aria-hidden="true" /> {{ h.firing_alerts }} firing
            </RouterLink>
          </div>
        </template>
      </Column>
      <Column v-for="m in ['cpu', 'memory', 'disk'] as const" :key="m" :field="m" sortable>
        <template #header>
          <span v-tooltip.top="m === 'disk' ? 'Fullest filesystem' : undefined" class="font-semibold">
            {{ m === 'cpu' ? 'CPU' : m === 'memory' ? 'Memory' : 'Disk' }}
          </span>
        </template>
        <template #body="{ data: h }: { data: Host }">
          <Skeleton v-if="!data" />
          <UsageMeter
            v-else
            :value="h.status === 'online' ? h[`${m}_percent`] : null"
            :label="`${h.display_name} ${m}`"
          />
        </template>
      </Column>
      <Column field="last_seen_at" header="Last seen" sortable>
        <template #body="{ data: h }: { data: Host }">
          <Skeleton v-if="!data" />
          <time
            v-else
            :datetime="h.last_seen_at ?? undefined"
            :title="formatDateTime(h.last_seen_at)"
            class="whitespace-nowrap"
          >
            {{ formatRelative(h.last_seen_at, now) }}
          </time>
        </template>
      </Column>
      <Column header="Actions" body-class="text-right" header-class="w-px">
        <template #body="{ data: h }: { data: Host }">
          <slot v-if="data" name="actions" :host="h">
            <Button
              as="router-link"
              :to="{ name: 'host', params: { id: h.id } }"
              :aria-label="`Open ${h.display_name}`"
              icon="pi pi-arrow-right"
              severity="secondary"
              text
              size="small"
            />
          </slot>
        </template>
      </Column>
    </DataTable>
  </div>
</template>
