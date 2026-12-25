<script setup lang="ts">
import Button from 'primevue/button'
import Dialog from 'primevue/dialog'
import InputText from 'primevue/inputtext'
import { ref, watch } from 'vue'
import FormField from '@/components/common/FormField.vue'
import { useAction } from '@/composables/useAction'
import { api } from '@/services/api'
import type { Enrollment } from '@/types/api'

const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ enrolled: [Enrollment] }>()
const { busy, fields, run } = useAction()
const name = ref('')
watch(visible, () => {
  name.value = ''
  fields.value = {}
})
async function submit() {
  let result: Enrollment | undefined
  if ((await run(async () => (result = await api.enrollHost(name.value)))) && result) {
    visible.value = false
    emit('enrolled', result)
  }
}
</script>

<template>
  <Dialog v-model:visible="visible" modal header="Add host" class="w-[28rem] max-w-[calc(100vw-2rem)]">
    <form id="enroll-form" @submit.prevent="submit">
      <FormField
        id="host-name"
        label="Name"
        :error="fields.display_name"
        hint="How this machine appears in Sentinel, for example web-01."
      >
        <InputText id="host-name" v-model="name" autofocus fluid maxlength="100" :invalid="!!fields.display_name" />
      </FormField>
    </form>
    <template #footer>
      <Button label="Cancel" severity="secondary" text @click="visible = false" />
      <Button type="submit" form="enroll-form" label="Create token" :loading="busy" :disabled="!name.trim()" />
    </template>
  </Dialog>
</template>
