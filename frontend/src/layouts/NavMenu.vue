<script setup lang="ts">
import { useRoute } from 'vue-router'
defineProps<{ collapsed?: boolean }>()
defineEmits<{ navigate: [] }>()
const route = useRoute()
const ITEMS = [
  { to: '/dashboard', label: 'Overview', icon: 'pi-objects-column' },
  { to: '/hosts', label: 'Hosts', icon: 'pi-server' },
  { to: '/metrics', label: 'Metrics', icon: 'pi-chart-line' },
  { to: '/alerts', label: 'Alerts', icon: 'pi-bell' },
  { to: '/settings', label: 'Settings', icon: 'pi-cog' },
]
const active = (to: string) => route.path === to || route.path.startsWith(`${to}/`)
</script>

<template>
  <nav aria-label="Main" class="flex flex-col gap-0.5 p-2">
    <RouterLink
      v-for="i in ITEMS"
      :key="i.to"
      v-tooltip.right="collapsed ? i.label : undefined"
      :to="i.to"
      :aria-current="active(i.to) ? 'page' : undefined"
      :aria-label="i.label"
      :class="[
        'flex h-9 items-center gap-2.5 rounded px-2.5',
        active(i.to) ? 'bg-raised font-medium text-ink' : 'text-ink-2 hover:bg-raised hover:text-ink',
      ]"
      @click="$emit('navigate')"
    >
      <i :class="['pi w-5 text-center', i.icon, { 'text-accent': active(i.to) }]" aria-hidden="true" />
      <span v-if="!collapsed">{{ i.label }}</span>
    </RouterLink>
  </nav>
</template>
