<script setup lang="ts">
import Skeleton from 'primevue/skeleton'
defineProps<{
  label: string
  value: string
  detail?: string
  icon?: string
  tone?: 'ok' | 'warn' | 'crit'
  loading?: boolean
}>()
const TONES = { ok: 'text-ok', warn: 'text-warn', crit: 'text-crit' }
</script>

<template>
  <div class="panel px-3 py-2.5">
    <div class="flex items-center gap-1.5 text-ink-2">
      <i v-if="icon" :class="['pi text-[0.85em]', icon, tone ? TONES[tone] : 'text-ink-3']" aria-hidden="true" />{{
        label
      }}
    </div>
    <Skeleton v-if="loading" width="60%" height="1.6rem" class="mt-1" />
    <div v-else class="mt-0.5 text-xl font-semibold tabular-nums">{{ value }}</div>
    <div class="min-h-5 truncate text-ink-3">{{ loading ? '' : detail }}</div>
  </div>
</template>
