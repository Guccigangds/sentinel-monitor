<script setup lang="ts">
import Button from 'primevue/button'
import Column from 'primevue/column'
import DataTable from 'primevue/datatable'
import Skeleton from 'primevue/skeleton'
import ToggleSwitch from 'primevue/toggleswitch'
import { useConfirm } from 'primevue/useconfirm'
import { computed, ref } from 'vue'
import RuleDialog from '@/components/alerts/RuleDialog.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useCatalogStore } from '@/stores/catalog'
import type { AlertRule, AlertRuleInput } from '@/types/api'
import { formatDuration, formatValue, operatorSymbol } from '@/utils/format'

const auth = useAuthStore()
const catalog = useCatalogStore()
const confirm = useConfirm()
const { busy, run } = useAction()
const { data, error, loading, reload } = useLiveQuery(
  async (s) => {
    await catalog.load()
    const [rules, hosts] = await Promise.all([api.rules(s), api.hosts({ page_size: 200 }, s)])
    return { rules: rules.items, hosts: new Map(hosts.items.map((h) => [h.id, h.display_name])) }
  },
  { topics: ['alerts', 'hosts'] },
)
const editing = ref<AlertRule | null>(null)
const dialog = ref(false)
const rules = computed(() => data.value?.rules ?? [])

function edit(rule: AlertRule | null) {
  editing.value = rule
  dialog.value = true
}
function toggle(r: AlertRule, enabled: boolean) {
  const input: AlertRuleInput = {
    name: r.name,
    description: r.description,
    metric_name: r.metric_name,
    condition_operator: r.condition_operator,
    threshold: r.threshold,
    evaluation_window_seconds: r.evaluation_window_seconds,
    severity: r.severity,
    host_id: r.host_id,
    enabled,
  }
  void run(() => api.updateRule(r.id, input), enabled ? 'Rule enabled' : 'Rule disabled').then(reload)
}
function remove(r: AlertRule) {
  confirm.require({
    header: `Delete ${r.name}?`,
    message: 'Its active alerts are closed. Past alerts stay in the history.',
    acceptProps: { label: 'Delete rule', severity: 'danger' },
    rejectProps: { label: 'Cancel', severity: 'secondary', text: true },
    accept: () => void run(() => api.deleteRule(r.id), 'Rule deleted').then((ok) => void (ok && reload())),
  })
}
const condition = (r: AlertRule) =>
  `${operatorSymbol(r.condition_operator)} ${formatValue(r.threshold, catalog.find(r.metric_name)?.unit ?? '')}` +
  (r.evaluation_window_seconds ? ` for ${formatDuration(r.evaluation_window_seconds)}` : '')
</script>

<template>
  <div class="panel p-3">
    <div class="flex items-center gap-2 pb-3">
      <p class="text-ink-2">Rules are evaluated in the background, whether or not anyone is signed in.</p>
      <Button
        v-if="auth.isAdmin"
        class="ml-auto shrink-0"
        label="New rule"
        icon="pi pi-plus"
        size="small"
        :disabled="!data"
        @click="edit(null)"
      />
    </div>
    <Skeleton v-if="loading && !data" height="8rem" />
    <StateMessage v-else-if="error && !data" :error="error" @retry="reload" />
    <DataTable
      v-else
      :value="rules"
      data-key="id"
      size="small"
      scrollable
      :pt="{ table: { 'aria-label': 'Alert rules' } }"
    >
      <template #empty>
        <StateMessage
          icon="pi-sliders-h"
          title="No alert rules yet"
          text="Create one to be told when a host needs attention."
        />
      </template>
      <Column field="name" header="Rule" sortable>
        <template #body="{ data: r }: { data: AlertRule }">
          <div class="font-medium">{{ r.name }}</div>
          <div v-if="r.description" class="max-w-md truncate text-ink-3" :title="r.description">
            {{ r.description }}
          </div>
        </template>
      </Column>
      <Column header="Condition">
        <template #body="{ data: r }: { data: AlertRule }">
          <div>{{ r.metric_name }}</div>
          <div class="text-ink-2 tabular-nums">{{ condition(r) }}</div>
        </template>
      </Column>
      <Column header="Applies to">
        <template #body="{ data: r }: { data: AlertRule }">{{
          r.host_id ? (data?.hosts.get(r.host_id) ?? 'One host') : 'All hosts'
        }}</template>
      </Column>
      <Column field="severity" header="Severity" sortable>
        <template #body="{ data: r }: { data: AlertRule }"><StatusBadge :value="r.severity" /></template>
      </Column>
      <Column header="State">
        <template #body="{ data: r }: { data: AlertRule }">
          <span v-if="!r.enabled" class="text-ink-3">Disabled</span>
          <span v-else-if="r.firing_count" class="text-crit"
            ><i class="pi pi-bell text-[0.85em]" aria-hidden="true" /> {{ r.firing_count }} firing</span
          >
          <span v-else-if="r.pending_count" class="text-warn"
            ><i class="pi pi-clock text-[0.85em]" aria-hidden="true" /> {{ r.pending_count }} pending</span
          >
          <span v-else>OK</span>
        </template>
      </Column>
      <Column v-if="auth.isAdmin" header="Enabled">
        <template #body="{ data: r }: { data: AlertRule }">
          <ToggleSwitch
            :model-value="r.enabled"
            :disabled="busy"
            :aria-label="`Enable ${r.name}`"
            @update:model-value="toggle(r, $event)"
          />
        </template>
      </Column>
      <Column v-if="auth.isAdmin" body-class="text-right whitespace-nowrap">
        <template #body="{ data: r }: { data: AlertRule }">
          <Button
            icon="pi pi-pencil"
            severity="secondary"
            text
            size="small"
            :aria-label="`Edit ${r.name}`"
            @click="edit(r)"
          />
          <Button
            icon="pi pi-trash"
            severity="secondary"
            text
            size="small"
            :aria-label="`Delete ${r.name}`"
            @click="remove(r)"
          />
        </template>
      </Column>
    </DataTable>
    <RuleDialog v-model:visible="dialog" :rule="editing" @saved="reload" />
  </div>
</template>
