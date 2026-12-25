<script setup lang="ts">
import Button from 'primevue/button'
import { computed } from 'vue'
import { errorMessage } from '@/services/http'

const props = defineProps<{ error?: unknown; title?: string; text?: string; icon?: string }>()
defineEmits<{ retry: [] }>()
const failed = computed(() => props.error !== undefined && props.error !== null)
</script>

<template>
  <div
    class="flex h-full min-h-32 flex-col items-center justify-center gap-1.5 p-4 text-center"
    :role="failed ? 'alert' : 'status'"
  >
    <i
      :class="['pi text-xl', failed ? 'pi-exclamation-triangle text-crit' : `${icon ?? 'pi-inbox'} text-ink-3`]"
      aria-hidden="true"
    />
    <p class="font-medium">{{ failed ? 'Could not load this data' : title }}</p>
    <p v-if="failed || text" class="max-w-md text-ink-2">{{ failed ? errorMessage(error) : text }}</p>
    <Button v-if="failed" label="Try again" size="small" severity="secondary" @click="$emit('retry')" />
    <slot />
  </div>
</template>
