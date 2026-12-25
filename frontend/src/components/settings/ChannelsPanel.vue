<script setup lang="ts">
import Button from 'primevue/button'
import Column from 'primevue/column'
import DataTable from 'primevue/datatable'
import Dialog from 'primevue/dialog'
import InputText from 'primevue/inputtext'
import ToggleSwitch from 'primevue/toggleswitch'
import { useConfirm } from 'primevue/useconfirm'
import { reactive, ref } from 'vue'
import FormField from '@/components/common/FormField.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import type { Channel, ChannelInput } from '@/types/api'
import { formatDateTime } from '@/utils/format'

const { data, error, reload } = useLiveQuery(api.channels, { topics: ['alerts', 'hosts'] })
const confirm = useConfirm()
const { busy, fields, run } = useAction()
const testing = useAction()
const visible = ref(false)
const editing = ref<Channel | null>(null)
const blank = (): ChannelInput => ({
  name: '',
  type: 'discord',
  webhook_url: '',
  notify_host_status: true,
  enabled: true,
})
const form = reactive(blank())

function open(c: Channel | null) {
  editing.value = c
  fields.value = {}
  Object.assign(form, blank(), c ? { name: c.name, notify_host_status: c.notify_host_status, enabled: c.enabled } : {})
  visible.value = true
}
async function submit() {
  const c = editing.value
  if (await run(() => (c ? api.updateChannel(c.id, { ...form }) : api.createChannel({ ...form })), 'Channel saved')) {
    visible.value = false
    form.webhook_url = ''
    void reload()
  }
}
function remove(c: Channel) {
  confirm.require({
    header: `Delete ${c.name}?`,
    message: 'Queued notifications for this channel are discarded.',
    acceptProps: { label: 'Delete channel', severity: 'danger' },
    rejectProps: { label: 'Cancel', severity: 'secondary', text: true },
    accept: () => void run(() => api.deleteChannel(c.id), 'Channel deleted').then((ok) => void (ok && reload())),
  })
}
const DELIVERY = { sent: 'Delivered', pending: 'Queued', failed: 'Failed' }
</script>

<template>
  <PanelCard title="Notification channels">
    <template #actions><Button label="Add channel" icon="pi pi-plus" size="small" @click="open(null)" /></template>
    <StateMessage v-if="error && !data" :error="error" @retry="reload" />
    <DataTable
      v-else
      :value="data?.items ?? []"
      data-key="id"
      size="small"
      scrollable
      :pt="{ table: { 'aria-label': 'Notification channels' } }"
    >
      <template #empty>
        <StateMessage
          v-if="data"
          icon="pi-send"
          title="No channels yet"
          text="Alerts still appear in Sentinel, but nobody is notified."
        />
      </template>
      <Column field="name" header="Name" />
      <Column header="Type"><template #body>Discord</template></Column>
      <Column header="Sends">
        <template #body="{ data: c }: { data: Channel }">
          {{ !c.enabled ? 'Nothing (disabled)' : c.notify_host_status ? 'Alerts and host status' : 'Alerts' }}
        </template>
      </Column>
      <Column header="Last delivery">
        <template #body="{ data: c }: { data: Channel }">
          <template v-if="c.last_delivery_status">
            <span :class="{ 'text-crit': c.last_delivery_status === 'failed' }">{{
              DELIVERY[c.last_delivery_status]
            }}</span>
            <span class="text-ink-3"> {{ formatDateTime(c.last_delivery_at) }}</span>
            <div v-if="c.last_delivery_error" class="text-crit">{{ c.last_delivery_error }}</div>
          </template>
          <span v-else class="text-ink-3">None yet</span>
        </template>
      </Column>
      <Column body-class="text-right whitespace-nowrap">
        <template #body="{ data: c }: { data: Channel }">
          <Button
            label="Send test"
            severity="secondary"
            text
            size="small"
            :loading="testing.busy.value"
            @click="testing.run(() => api.testChannel(c.id), 'Test message delivered')"
          />
          <Button
            icon="pi pi-pencil"
            severity="secondary"
            text
            size="small"
            :aria-label="`Edit ${c.name}`"
            @click="open(c)"
          />
          <Button
            icon="pi pi-trash"
            severity="secondary"
            text
            size="small"
            :aria-label="`Delete ${c.name}`"
            @click="remove(c)"
          />
        </template>
      </Column>
    </DataTable>
    <Dialog
      v-model:visible="visible"
      modal
      :header="editing ? 'Edit channel' : 'Add Discord channel'"
      class="w-[32rem] max-w-[calc(100vw-2rem)]"
    >
      <form id="channel-form" class="flex flex-col gap-4" @submit.prevent="submit">
        <FormField id="channel-name" label="Name" :error="fields.name">
          <InputText id="channel-name" v-model="form.name" autofocus fluid maxlength="100" />
        </FormField>
        <FormField
          id="channel-url"
          label="Webhook URL"
          :error="fields.webhook_url"
          :hint="
            editing
              ? 'Stored encrypted and never shown. Leave empty to keep it.'
              : 'Discord: channel settings, Integrations, Webhooks. Stored encrypted and never shown again.'
          "
        >
          <InputText id="channel-url" v-model="form.webhook_url" autocomplete="off" spellcheck="false" fluid />
        </FormField>
        <div class="flex items-center gap-3">
          <ToggleSwitch v-model="form.notify_host_status" input-id="channel-hosts" /><label for="channel-hosts"
            >Notify when hosts go offline or return</label
          >
        </div>
        <div class="flex items-center gap-3">
          <ToggleSwitch v-model="form.enabled" input-id="channel-enabled" /><label for="channel-enabled">Enabled</label>
        </div>
      </form>
      <template #footer>
        <Button label="Cancel" severity="secondary" text @click="visible = false" />
        <Button type="submit" form="channel-form" label="Save channel" :loading="busy" />
      </template>
    </Dialog>
  </PanelCard>
</template>
