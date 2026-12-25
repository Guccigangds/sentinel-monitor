<script setup lang="ts">
import Select from 'primevue/select'
import { computed } from 'vue'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'

const model = defineModel<string | null>({ required: true })
defineProps<{ inputId?: string; fluid?: boolean }>()
const { data } = useLiveQuery((s) => api.hosts({ page_size: 200, sort: 'name' }, s), { topics: ['hosts'] })
const options = computed(() => [
  { label: 'All hosts', value: null },
  ...(data.value?.items ?? []).map((h) => ({ label: h.display_name, value: h.id })),
])
</script>

<template>
  <Select
    v-model="model"
    :input-id="inputId"
    :options="options"
    option-label="label"
    option-value="value"
    placeholder="All hosts"
    :aria-label="inputId ? undefined : 'Host'"
    :filter="options.length > 8"
    :fluid="fluid"
  />
</template>
