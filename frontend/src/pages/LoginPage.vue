<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Message from 'primevue/message'
import Password from 'primevue/password'
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import FormField from '@/components/common/FormField.vue'
import AuthLayout from '@/layouts/AuthLayout.vue'
import { safeNext } from '@/router'
import { errorMessage } from '@/services/http'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const email = ref('')
const password = ref('')
const busy = ref(false)
const problem = ref('')

async function submit() {
  busy.value = true
  problem.value = ''
  try {
    await auth.login(email.value, password.value)
    await router.push(safeNext(route.query.next))
  } catch (e) {
    problem.value = errorMessage(e)
    password.value = ''
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AuthLayout title="Sign in">
    <form class="flex flex-col gap-4" @submit.prevent="submit">
      <Message v-if="problem" severity="error" role="alert">{{ problem }}</Message>
      <Message v-else-if="route.query.expired" severity="info">Your session has ended. Sign in again.</Message>
      <FormField id="email" label="Email">
        <InputText id="email" v-model="email" type="email" autocomplete="username" required autofocus fluid />
      </FormField>
      <FormField id="password" label="Password">
        <Password
          v-model="password"
          input-id="password"
          :feedback="false"
          toggle-mask
          fluid
          :input-props="{ autocomplete: 'current-password', required: true }"
        />
      </FormField>
      <Button type="submit" label="Sign in" :loading="busy" :disabled="!email || !password" />
    </form>
  </AuthLayout>
</template>
