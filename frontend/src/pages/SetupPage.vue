<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Password from 'primevue/password'
import { computed, reactive } from 'vue'
import { useRouter } from 'vue-router'
import FormField from '@/components/common/FormField.vue'
import { useAction } from '@/composables/useAction'
import AuthLayout from '@/layouts/AuthLayout.vue'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const router = useRouter()
const { busy, fields, run } = useAction()
const form = reactive({ setup_token: '', display_name: '', email: '', password: '', confirm: '' })
const mismatch = computed(() => (form.confirm && form.confirm !== form.password ? 'The passwords do not match.' : ''))
const complete = computed(() => Object.values(form).every(Boolean) && !mismatch.value)

async function submit() {
  const { setup_token, display_name, email, password } = form
  if (await run(() => auth.setup({ setup_token, display_name, email, password }))) await router.push('/dashboard')
}
</script>

<template>
  <AuthLayout title="Create the administrator" text="This runs once, before anyone can sign in.">
    <form class="flex flex-col gap-4" @submit.prevent="submit">
      <FormField id="setup-token" label="Setup token" hint="Printed in the backend log at startup.">
        <InputText id="setup-token" v-model="form.setup_token" autocomplete="off" autofocus fluid />
      </FormField>
      <FormField id="display-name" label="Name" :error="fields.display_name">
        <InputText
          id="display-name"
          v-model="form.display_name"
          autocomplete="name"
          fluid
          :invalid="!!fields.display_name"
        />
      </FormField>
      <FormField id="email" label="Email" :error="fields.email">
        <InputText
          id="email"
          v-model="form.email"
          type="email"
          autocomplete="username"
          fluid
          :invalid="!!fields.email"
        />
      </FormField>
      <FormField id="password" label="Password" :error="fields.password" hint="At least 12 characters.">
        <Password
          v-model="form.password"
          input-id="password"
          :feedback="false"
          toggle-mask
          fluid
          :invalid="!!fields.password"
          :input-props="{ autocomplete: 'new-password' }"
        />
      </FormField>
      <FormField id="confirm" label="Repeat password" :error="mismatch">
        <Password
          v-model="form.confirm"
          input-id="confirm"
          :feedback="false"
          fluid
          :input-props="{ autocomplete: 'new-password' }"
        />
      </FormField>
      <Button type="submit" label="Create administrator" :loading="busy" :disabled="!complete" />
    </form>
  </AuthLayout>
</template>
