<script setup lang="ts">
import { computed } from 'vue'
import StatTile from '@/components/common/StatTile.vue'
import type { Summary } from '@/types/api'
import { formatBytes, formatValue, NO_DATA } from '@/utils/format'

const props = defineProps<{ summary: Summary | null }>()
interface Tile {
  label: string
  value: string
  detail?: string
  icon: string
  tone?: 'ok' | 'warn' | 'crit'
}
const tiles = computed<Tile[]>(() => {
  const s = props.summary
  if (!s) {
    return [
      'Total hosts',
      'Online',
      'Offline',
      'Active alerts',
      'Average CPU',
      'Average memory',
      'Disk capacity',
      'Network',
    ].map((label) => ({ label, value: '', icon: 'pi-circle' }))
  }
  const { critical, warning, info } = s.alerts_by_severity
  const rx = s.network_receive_bytes_per_second
  const tx = s.network_transmit_bytes_per_second
  return [
    {
      label: 'Total hosts',
      value: String(s.hosts_total),
      detail: s.hosts_pending ? `${s.hosts_pending} awaiting agent` : undefined,
      icon: 'pi-server',
    },
    {
      label: 'Online',
      value: String(s.hosts_online),
      icon: 'pi-check-circle',
      tone: s.hosts_online ? 'ok' : undefined,
    },
    {
      label: 'Offline',
      value: String(s.hosts_offline),
      icon: 'pi-times-circle',
      tone: s.hosts_offline ? 'crit' : undefined,
    },
    {
      label: 'Active alerts',
      value: String(s.active_alerts),
      detail: s.active_alerts ? `${critical} critical, ${warning} warning, ${info} info` : 'Nothing is firing',
      icon: 'pi-bell',
      tone: critical ? 'crit' : s.active_alerts ? 'warn' : undefined,
    },
    { label: 'Average CPU', value: formatValue(s.avg_cpu_percent, '%'), detail: 'Online hosts', icon: 'pi-microchip' },
    {
      label: 'Average memory',
      value: formatValue(s.avg_memory_percent, '%'),
      detail: 'Online hosts',
      icon: 'pi-database',
    },
    {
      label: 'Disk capacity',
      value: formatValue(s.disk_total_bytes, 'By'),
      detail: s.disk_used_bytes === null ? undefined : `${formatBytes(s.disk_used_bytes)} used`,
      icon: 'pi-box',
    },
    {
      label: 'Network',
      value: rx === null || tx === null ? NO_DATA : formatValue(rx + tx, 'By/s'),
      detail: rx === null || tx === null ? undefined : `↓ ${formatValue(rx, 'By/s')}  ↑ ${formatValue(tx, 'By/s')}`,
      icon: 'pi-arrow-right-arrow-left',
    },
  ]
})
</script>

<template>
  <div class="grid grid-cols-2 gap-3 md:grid-cols-4" data-testid="summary">
    <StatTile v-for="t in tiles" :key="t.label" v-bind="t" :loading="!summary" />
  </div>
</template>
