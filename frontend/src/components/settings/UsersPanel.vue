<script setup lang="ts">
import Button from 'primevue/button'
import Column from 'primevue/column'
import DataTable, { type DataTablePageEvent } from 'primevue/datatable'
import Dialog from 'primevue/dialog'
import InputText from 'primevue/inputtext'
import Password from 'primevue/password'
import Select from 'primevue/select'
import { useConfirm } from 'primevue/useconfirm'
import { reactive, ref } from 'vue'
import FormField from '@/components/common/FormField.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { AuditLog, Role, User } from '@/types/api'
import { formatDateTime } from '@/utils/format'

const auth = useAuthStore()
const confirm = useConfirm()
const { data: users, error, reload } = useLiveQuery(api.users)
const { busy, fields, run } = useAction()
const visible = ref(false)
const blank = () => ({ email: '', display_name: '', password: '', role: 'viewer' as Role })
const form = reactive(blank())
const ROLES = [
  { label: 'Viewer: can see everything except settings', value: 'viewer' },
  { label: 'Administrator: full control', value: 'admin' },
]
function open() {
  Object.assign(form, blank())
  fields.value = {}
  visible.value = true
}
async function submit() {
  if (await run(() => api.createUser({ ...form }), 'User created')) {
    visible.value = false
    form.password = ''
    void refresh()
  }
}
function remove(u: User) {
  confirm.require({
    header: `Delete ${u.display_name}?`,
    message: 'They are signed out immediately and can no longer sign in.',
    acceptProps: { label: 'Delete user', severity: 'danger' },
    rejectProps: { label: 'Cancel', severity: 'secondary', text: true },
    accept: () => void run(() => api.deleteUser(u.id), 'User deleted').then((ok) => void (ok && refresh())),
  })
}

const SIZE = 15
const page = ref(1)
const audit = useLiveQuery((s) => api.auditLogs({ page: page.value, page_size: SIZE }, s), { key: () => page.value })
const refresh = () => Promise.all([reload(), audit.reload()])
</script>

<template>
  <div class="flex flex-col gap-3">
    <PanelCard title="Users">
      <template #actions><Button label="Add user" icon="pi pi-plus" size="small" @click="open" /></template>
      <StateMessage v-if="error && !users" :error="error" @retry="reload" />
      <DataTable
        v-else
        :value="users?.items ?? []"
        data-key="id"
        size="small"
        scrollable
        :pt="{ table: { 'aria-label': 'Users' } }"
      >
        <Column field="display_name" header="Name" />
        <Column field="email" header="Email" />
        <Column header="Role"
          ><template #body="{ data: u }: { data: User }">{{
            u.role === 'admin' ? 'Administrator' : 'Viewer'
          }}</template></Column
        >
        <Column header="Last sign-in"
          ><template #body="{ data: u }: { data: User }">{{ formatDateTime(u.last_login_at) }}</template></Column
        >
        <Column body-class="text-right">
          <template #body="{ data: u }: { data: User }">
            <Button
              v-if="u.id !== auth.user?.id"
              icon="pi pi-trash"
              severity="secondary"
              text
              size="small"
              :aria-label="`Delete ${u.display_name}`"
              @click="remove(u)"
            />
          </template>
        </Column>
      </DataTable>
    </PanelCard>
    <PanelCard title="Audit log">
      <StateMessage v-if="audit.error.value && !audit.data.value" :error="audit.error.value" @retry="audit.reload" />
      <DataTable
        v-else
        :value="audit.data.value?.items ?? []"
        data-key="id"
        size="small"
        lazy
        scrollable
        paginator
        :rows="SIZE"
        :first="(page - 1) * SIZE"
        :total-records="audit.data.value?.pagination.total ?? 0"
        :pt="{ table: { 'aria-label': 'Audit log' } }"
        @page="(e: DataTablePageEvent) => (page = e.page + 1)"
      >
        <Column header="Time"
          ><template #body="{ data: a }: { data: AuditLog }"
            ><span class="whitespace-nowrap">{{ formatDateTime(a.occurred_at) }}</span></template
          ></Column
        >
        <Column header="Who"
          ><template #body="{ data: a }: { data: AuditLog }">{{ a.actor || 'Not signed in' }}</template></Column
        >
        <Column field="action" header="Action" />
        <Column header="Details">
          <template #body="{ data: a }: { data: AuditLog }">
            <span class="text-ink-2">{{
              Object.entries(a.details)
                .map(([k, v]) => `${k}: ${String(v)}`)
                .join(', ')
            }}</span>
          </template>
        </Column>
        <Column field="ip_address" header="Address" />
      </DataTable>
    </PanelCard>
    <Dialog v-model:visible="visible" modal header="Add user" class="w-[28rem] max-w-[calc(100vw-2rem)]">
      <form id="user-form" class="flex flex-col gap-4" @submit.prevent="submit">
        <FormField id="user-name" label="Name" :error="fields.display_name"
          ><InputText id="user-name" v-model="form.display_name" autofocus fluid
        /></FormField>
        <FormField id="user-email" label="Email" :error="fields.email"
          ><InputText id="user-email" v-model="form.email" type="email" autocomplete="off" fluid
        /></FormField>
        <FormField id="user-password" label="Initial password" :error="fields.password" hint="At least 12 characters.">
          <Password
            v-model="form.password"
            input-id="user-password"
            :feedback="false"
            toggle-mask
            fluid
            :input-props="{ autocomplete: 'new-password' }"
          />
        </FormField>
        <FormField id="user-role" label="Role" :error="fields.role">
          <Select
            v-model="form.role"
            input-id="user-role"
            :options="ROLES"
            option-label="label"
            option-value="value"
            fluid
          />
        </FormField>
      </form>
      <template #footer>
        <Button label="Cancel" severity="secondary" text @click="visible = false" />
        <Button type="submit" form="user-form" label="Create user" :loading="busy" />
      </template>
    </Dialog>
  </div>
</template>
