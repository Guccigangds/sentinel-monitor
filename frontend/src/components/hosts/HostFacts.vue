<script setup lang="ts">
import { computed } from 'vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { useNow } from '@/composables/useNow'
import type { Host } from '@/types/api'
import { formatDateTime, formatDuration, formatRelative, NO_DATA } from '@/utils/format'

const props = defineProps<{ host: Host }>()
const now = useNow()
const facts = computed(() => {
  const h = props.host
  return [
    ['Hostname', h.hostname || NO_DATA],
    ['Operating system', [h.operating_system, h.platform_version].filter(Boolean).join(' ') || NO_DATA],
    ['Architecture', h.architecture ? `${h.architecture}, ${h.cpu_cores} cores` : NO_DATA],
    [
      'Uptime',
      h.boot_time && h.status === 'online' ? formatDuration((now.value - Date.parse(h.boot_time)) / 1000) : NO_DATA,
    ],
    ['Agent version', h.agent_version || NO_DATA],
    ['Agent token', h.agent_token_prefix ? `${h.agent_token_prefix}…` : 'Revoked'],
    ['Registered', formatDateTime(h.created_at)],
  ] as const
})
</script>

<template>
  <dl class="panel grid grid-cols-2 gap-x-4 gap-y-2.5 p-3 md:grid-cols-4">
    <div>
      <dt class="text-ink-3">Status</dt>
      <dd class="font-medium" data-testid="host-status">
        <StatusBadge :value="host.status" />
        <span class="ml-2 font-normal text-ink-3">{{ formatRelative(host.last_seen_at, now) }}</span>
      </dd>
    </div>
    <div v-for="[label, value] in facts" :key="label" class="min-w-0">
      <dt class="text-ink-3">{{ label }}</dt>
      <dd class="truncate" :title="value">{{ value }}</dd>
    </div>
  </dl>
</template>
