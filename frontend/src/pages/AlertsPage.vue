<script setup lang="ts">
import Button from 'primevue/button'
import Select from 'primevue/select'
import { ref } from 'vue'
import { useRoute } from 'vue-router'
import AlertTable from '@/components/alerts/AlertTable.vue'
import AlertTimeline from '@/components/alerts/AlertTimeline.vue'
import HostSelect from '@/components/common/HostSelect.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import { useTimeRangeStore } from '@/stores/timeRange'
import type { Severity } from '@/types/api'

const range = useTimeRangeStore()
const route = useRoute()
const severity = ref<Severity | ''>('')
const host = ref<string | null>(typeof route.query.host === 'string' ? route.query.host : null)
const SEVERITIES = [
  { label: 'All severities', value: '' },
  { label: 'Critical', value: 'critical' },
  { label: 'Warning', value: 'warning' },
  { label: 'Info', value: 'info' },
]
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-center gap-2">
      <Select
        v-model="severity"
        :options="SEVERITIES"
        option-label="label"
        option-value="value"
        placeholder="All severities"
        aria-label="Severity"
      />
      <HostSelect v-model="host" />
      <Button
        as="router-link"
        to="/alerts/rules"
        label="Alert rules"
        icon="pi pi-sliders-h"
        severity="secondary"
        class="ml-auto"
      />
    </div>
    <PanelCard title="Active alerts"><AlertTable status="firing" :severity="severity" :host-id="host" /></PanelCard>
    <AlertTimeline :severity="severity" :host-id="host" />
    <PanelCard title="Resolved alerts">
      <AlertTable
        status="resolved"
        :severity="severity"
        :host-id="host"
        :range="range.resolve"
        :range-key="range.key"
        :page-size="10"
      />
    </PanelCard>
  </div>
</template>
