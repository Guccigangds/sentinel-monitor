<script setup lang="ts">
import { computed } from 'vue'
import type { HostState, Severity } from '@/types/api'

// Every state has its own icon and label, so colour is never the only cue.
const props = defineProps<{ value: HostState | Severity | 'firing' | 'resolved' | 'revoked' }>()

const LOOK = {
  online: ['pi-check-circle', 'Online', 'text-ok'],
  offline: ['pi-times-circle', 'Offline', 'text-crit'],
  pending: ['pi-clock', 'Awaiting agent', 'text-ink-3'],
  revoked: ['pi-ban', 'Revoked', 'text-warn'],
  critical: ['pi-exclamation-circle', 'Critical', 'text-crit'],
  warning: ['pi-exclamation-triangle', 'Warning', 'text-warn'],
  info: ['pi-info-circle', 'Info', 'text-accent'],
  firing: ['pi-bell', 'Firing', 'text-crit'],
  resolved: ['pi-check', 'Resolved', 'text-ok'],
} as const
const look = computed(() => LOOK[props.value])
</script>

<template>
  <span class="inline-flex items-center gap-1.5 whitespace-nowrap">
    <i :class="['pi text-[0.9em]', look[0], look[2]]" aria-hidden="true" />{{ look[1] }}
  </span>
</template>
