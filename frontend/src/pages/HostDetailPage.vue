<script setup lang="ts">
import Button from 'primevue/button'
import Menu from 'primevue/menu'
import Message from 'primevue/message'
import Skeleton from 'primevue/skeleton'
import { computed, inject, ref, watchEffect } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AlertTable from '@/components/alerts/AlertTable.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import DiskPanel from '@/components/hosts/DiskPanel.vue'
import HostFacts from '@/components/hosts/HostFacts.vue'
import TokenDialog from '@/components/hosts/TokenDialog.vue'
import ChartPanel from '@/components/metrics/ChartPanel.vue'
import { useHostActions } from '@/composables/useHostActions'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { useMetricChart } from '@/composables/useMetricChart'
import { pageTitleKey } from '@/layouts/pageTitle'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const id = String(route.params.id)

const { data: host, error, reload } = useLiveQuery((s) => api.host(id, s), { topics: ['hosts', 'metrics'] })
const snapshot = useLiveQuery((s) => api.snapshot(id, s), { topics: ['metrics'], minInterval: () => 10_000 })
const title = inject(pageTitleKey, ref(''))
watchEffect(() => (title.value = host.value?.display_name ?? ''))

const cpu = useMetricChart(() => [
  { metric: 'system.cpu.utilization', hostId: id, attributes: { cpu: 'total' }, name: 'CPU' },
])
const memory = useMetricChart(() => [{ metric: 'system.memory.utilization', hostId: id, name: 'Memory' }])
const network = useMetricChart(() =>
  (['receive', 'transmit'] as const).map((direction) => ({
    metric: 'system.network.throughput',
    hostId: id,
    attributes: { direction },
    name: direction === 'receive' ? 'Received' : 'Sent',
  })),
)
const charts = computed(() => [
  { title: 'CPU utilization', q: cpu },
  { title: 'Memory utilization', q: memory },
  { title: 'Network throughput', q: network },
])

const menu = ref<InstanceType<typeof Menu>>()
const actions = useHostActions(
  () => void reload(),
  () => void router.push('/hosts'),
)
const { enrollment } = actions
const items = computed(() => (host.value ? actions.menu(host.value) : []))
</script>

<template>
  <StateMessage v-if="error && !host" class="panel" :error="error" @retry="reload" />
  <div v-else class="flex flex-col gap-3">
    <Skeleton v-if="!host" height="7rem" />
    <template v-else>
      <Message v-if="host.status === 'pending'" severity="info">
        This host is waiting for its agent. Data appears here within seconds of the agent's first connection.
      </Message>
      <Message v-else-if="host.status === 'offline'" severity="warn">
        The agent has stopped reporting. Values below are the last ones received.
      </Message>
      <div v-if="auth.isAdmin" class="flex justify-end">
        <Button
          label="Manage"
          icon="pi pi-chevron-down"
          icon-pos="right"
          severity="secondary"
          size="small"
          aria-haspopup="menu"
          @click="menu?.toggle($event)"
        />
        <Menu ref="menu" :model="items" popup />
      </div>
      <HostFacts :host="host" />
    </template>
    <div class="grid gap-3 xl:grid-cols-2">
      <ChartPanel
        v-for="c in charts"
        :key="c.title"
        :title="c.title"
        :data="c.q.data.value"
        :loading="c.q.loading.value"
        :error="c.q.error.value"
        @retry="c.q.reload"
      />
      <DiskPanel :samples="snapshot.data.value?.items ?? null" :error="snapshot.error.value" @retry="snapshot.reload" />
    </div>
    <PanelCard title="Recent alerts"><AlertTable :host-id="id" :page-size="5" /></PanelCard>
    <TokenDialog :enrollment="enrollment" @close="enrollment = null" />
  </div>
</template>
