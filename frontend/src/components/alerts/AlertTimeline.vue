<script setup lang="ts">
import { computed } from 'vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import { useTimeRangeStore } from '@/stores/timeRange'
import type { Severity } from '@/types/api'
import { formatDateTime } from '@/utils/format'
import { timelineRows } from '@/utils/timeline'

const props = defineProps<{ severity: Severity | ''; hostId: string | null }>()
const range = useTimeRangeStore()
const LIMIT = 200

const { data, error, loading, reload } = useLiveQuery(
  async (s) => {
    const { start, end } = range.resolve()
    const page = await api.alertEvents(
      {
        severity: props.severity,
        host_id: props.hostId,
        start: start.toISOString(),
        end: end.toISOString(),
        page_size: LIMIT,
      },
      s,
    )
    return { start, end, page }
  },
  { key: () => [range.key, props.severity, props.hostId].join('|'), topics: ['alerts'] },
)
const rows = computed(() => (data.value ? timelineRows(data.value.page.items, data.value.start, data.value.end) : []))
const hint = computed(() =>
  (data.value?.page.pagination.total ?? 0) > LIMIT
    ? `Latest ${LIMIT} of ${data.value?.page.pagination.total} events`
    : undefined,
)
const COLORS = { critical: 'bg-crit', warning: 'bg-warn', info: 'bg-accent' }
</script>

<template>
  <PanelCard title="Timeline" :hint="hint">
    <StateMessage v-if="error && !data" :error="error" @retry="reload" />
    <StateMessage v-else-if="!loading && rows.length === 0" icon="pi-calendar" title="No alerts in this time range" />
    <div v-else class="flex max-h-72 flex-col gap-1.5 overflow-y-auto">
      <div v-for="r in rows" :key="r.key" class="grid grid-cols-[minmax(8rem,14rem)_1fr] items-center gap-3">
        <div class="min-w-0">
          <div class="truncate" :title="r.rule">{{ r.rule }}</div>
          <div class="truncate text-ink-3">{{ r.host }}</div>
        </div>
        <ul class="relative h-4 rounded bg-raised">
          <li
            v-for="b in r.bars"
            :key="b.id"
            v-tooltip.top="b.label"
            tabindex="0"
            :aria-label="b.label"
            :class="['absolute inset-y-0.5 min-w-1.5 rounded-sm', COLORS[b.severity]]"
            :style="{ left: `${b.left}%`, width: `${b.width}%` }"
          />
        </ul>
      </div>
      <div v-if="data" class="grid grid-cols-[minmax(8rem,14rem)_1fr] gap-3 text-ink-3">
        <span />
        <div class="flex justify-between">
          <span>{{ formatDateTime(data.start.toISOString()) }}</span><span>{{
            formatDateTime(data.end.toISOString())
          }}</span>
        </div>
      </div>
    </div>
  </PanelCard>
</template>
