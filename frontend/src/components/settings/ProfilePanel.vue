<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Password from 'primevue/password'
import { reactive, ref } from 'vue'
import FormField from '@/components/common/FormField.vue'
import PanelCard from '@/components/common/PanelCard.vue'
import { useAction } from '@/composables/useAction'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/utils/format'

const auth = useAuthStore()
const name = ref(auth.user?.display_name ?? '')
const profile = useAction()
const saveProfile = () =>
  profile.run(async () => {
    auth.user = (await api.updateProfile(name.value)).user
  }, 'Profile saved')

const security = useAction()
const form = reactive({ current: '', next: '', confirm: '' })
async function savePassword() {
  if (form.next !== form.confirm) {
    security.fields.value = { confirm: 'The passwords do not match.' }
    return
  }
  if (await security.run(() => api.changePassword(form.current, form.next), 'Password changed'))
    Object.assign(form, { current: '', next: '', confirm: '' })
}
</script>

<template>
  <div class="grid items-start gap-3 lg:grid-cols-2">
    <PanelCard title="Profile">
      <form class="flex flex-col gap-4" @submit.prevent="saveProfile">
        <FormField id="profile-name" label="Name" :error="profile.fields.value.display_name">
          <InputText id="profile-name" v-model="name" fluid maxlength="100" autocomplete="name" />
        </FormField>
        <dl class="grid grid-cols-2 gap-2">
          <div>
            <dt class="text-ink-3">Email</dt>
            <dd class="break-all">{{ auth.user?.email }}</dd>
          </div>
          <div>
            <dt class="text-ink-3">Role</dt>
            <dd>{{ auth.isAdmin ? 'Administrator' : 'Viewer' }}</dd>
          </div>
          <div>
            <dt class="text-ink-3">Last sign-in</dt>
            <dd>{{ formatDateTime(auth.user?.last_login_at ?? null) }}</dd>
          </div>
        </dl>
        <div><Button type="submit" label="Save profile" size="small" :loading="profile.busy.value" /></div>
      </form>
    </PanelCard>
    <PanelCard title="Password">
      <form class="flex flex-col gap-4" @submit.prevent="savePassword">
        <FormField id="current-password" label="Current password" :error="security.fields.value.current_password">
          <Password
            v-model="form.current"
            input-id="current-password"
            :feedback="false"
            fluid
            :input-props="{ autocomplete: 'current-password' }"
          />
        </FormField>
        <FormField
          id="new-password"
          label="New password"
          :error="security.fields.value.new_password"
          hint="At least 12 characters."
        >
          <Password
            v-model="form.next"
            input-id="new-password"
            :feedback="false"
            fluid
            :input-props="{ autocomplete: 'new-password' }"
          />
        </FormField>
        <FormField id="confirm-password" label="Repeat new password" :error="security.fields.value.confirm">
          <Password
            v-model="form.confirm"
            input-id="confirm-password"
            :feedback="false"
            fluid
            :input-props="{ autocomplete: 'new-password' }"
          />
        </FormField>
        <p class="text-ink-2">Changing the password signs out all your other sessions.</p>
        <div>
          <Button
            type="submit"
            label="Change password"
            size="small"
            :loading="security.busy.value"
            :disabled="!form.current || !form.next || !form.confirm"
          />
        </div>
      </form>
    </PanelCard>
  </div>
</template>
