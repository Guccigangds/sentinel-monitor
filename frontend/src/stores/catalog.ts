import { ref } from 'vue'
import { defineStore } from 'pinia'
import { api } from '@/services/api'
import type { MetricDefinition } from '@/types/api'

/** The metric catalogue is fixed per server version, so it is loaded once. */
export const useCatalogStore = defineStore('catalog', () => {
  const metrics = ref<MetricDefinition[]>([])
  let pending: Promise<void> | null = null

  function load(): Promise<void> {
    pending ??= api.catalog().then(
      (r) => {
        metrics.value = r.items
      },
      (e: unknown) => {
        pending = null
        throw e
      },
    )
    return pending
  }
  const find = (name: string) => metrics.value.find((m) => m.name === name)
  return { metrics, load, find }
})
