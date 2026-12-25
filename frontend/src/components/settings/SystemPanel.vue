<script setup lang="ts">
import Button from 'primevue/button'
import InputNumber from 'primevue/inputnumber'
import { computed, ref, watch } from 'vue'
import FormField from '@/components/common/FormField.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { formatBytes, formatDuration } from '@/utils/format'

const auth = useAuthStore()
const { data: retention, error: retentionError, reload: reloadRetention } = useLiveQuery(api.retention)
const { data: info, error, reload } = useLiveQuery(api.systemInfo)
const days = ref<number | null>(null)
watch(retention, (r) => (days.value = r?.raw_days ?? null))
const { busy, fields, run } = useAction()
const save = () =>
  run(() => api.setRetention(days.value ?? 0), 'Retention saved').then((ok) => void (ok && reloadRetention()))

const rows = computed(() => {
  const i = info.value
  if (!i) return []
  return [
    ['Version', i.version],
    ['Uptime', formatDuration(i.uptime_seconds)],
    ['PostgreSQL', i.database_version],
    ['Database size', formatBytes(i.database_size_bytes)],
    ['Metric series', i.series_count.toLocaleString()],
    ['Stored samples (estimate)', Math.round(i.approx_points).toLocaleString()],
    ['Live dashboard connections', String(i.stream_clients)],
    ['Alert evaluation', `Every ${formatDuration(i.alert_interval_seconds)}`],
    ['Host counts as offline after', formatDuration(i.host_offline_after_seconds)],
  ]
})
</script>

<template>
  <div class="grid items-start gap-3 lg:grid-cols-2">
    <PanelCard title="Retention">
      <StateMessage v-if="retentionError && !retention" :error="retentionError" @retry="reloadRetention" />
      <form v-else class="flex flex-col gap-4" @submit.prevent="save">
        <FormField id="retention" label="Keep raw metrics for (days)" :error="fields.raw_days">
          <InputNumber
            v-model="days"
            input-id="retention"
            :min="1"
            :max="365"
            :disabled="!auth.isAdmin"
            show-buttons
            fluid
          />
        </FormField>
        <p class="text-ink-2">
          Older samples are deleted permanently by a background job. Lowering this value deletes data at the next run.
        </p>
        <div v-if="auth.isAdmin">
          <Button
            type="submit"
            label="Save retention"
            size="small"
            :loading="busy"
            :disabled="days === null || days === retention?.raw_days"
          />
        </div>
      </form>
    </PanelCard>
    <PanelCard title="System">
      <StateMessage v-if="error && !info" :error="error" @retry="reload" />
      <dl v-else class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5">
        <template v-for="[label, value] in rows" :key="label">
          <dt class="text-ink-3">{{ label }}</dt>
          <dd class="tabular-nums">{{ value }}</dd>
        </template>
      </dl>
    </PanelCard>
  </div>
</template>
