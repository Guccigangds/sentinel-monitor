<script setup lang="ts">
import { computed } from 'vue'
import { NO_DATA } from '@/utils/format'

const props = defineProps<{ value: number | null; label: string }>()
const tone = computed(() => {
  const v = props.value ?? 0
  return v >= 90 ? 'bg-crit' : v >= 75 ? 'bg-warn' : 'bg-accent'
})
</script>

<template>
  <span v-if="value === null" class="text-ink-3" :aria-label="`${label}: no data`">{{ NO_DATA }}</span>
  <div v-else class="flex items-center gap-2">
    <span class="w-12 text-right tabular-nums">{{ value.toFixed(1) }}%</span>
    <div
      class="h-1.5 w-16 overflow-hidden rounded-full bg-raised"
      role="meter"
      :aria-label="label"
      :aria-valuenow="Math.round(value)"
      aria-valuemin="0"
      aria-valuemax="100"
    >
      <div :class="['h-full rounded-full', tone]" :style="{ width: `${Math.min(100, value)}%` }" />
    </div>
  </div>
</template>
