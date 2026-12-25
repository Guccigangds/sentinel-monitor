<script setup lang="ts">
import { watch } from 'vue'
import { useMetricChart, type ChartQuery } from '@/composables/useMetricChart'
import type { QueryResult } from '@/types/api'
import ChartPanel from './ChartPanel.vue'

const props = defineProps<{ query: ChartQuery; title: string }>()
const emit = defineEmits<{ result: [QueryResult | null] }>()
const { data, error, loading, reload } = useMetricChart(() => [props.query])
watch(data, (d) => emit('result', d?.results[0] ?? null))
</script>

<template>
  <ChartPanel :title="title" :data="data" :loading="loading" :error="error" tall @retry="reload" />
</template>
