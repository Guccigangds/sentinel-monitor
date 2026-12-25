<script setup lang="ts">
import Button from 'primevue/button'
import Menu from 'primevue/menu'
import { ref } from 'vue'
import EnrollDialog from '@/components/hosts/EnrollDialog.vue'
import HostTable from '@/components/hosts/HostTable.vue'
import TokenDialog from '@/components/hosts/TokenDialog.vue'
import { useHostActions } from '@/composables/useHostActions'
import { useAuthStore } from '@/stores/auth'
import type { Host } from '@/types/api'

const auth = useAuthStore()
const table = ref<InstanceType<typeof HostTable>>()
const menu = ref<InstanceType<typeof Menu>>()
const items = ref<ReturnType<typeof actions.menu>>([])
const enrolling = ref(false)
const reload = () => void table.value?.reload()
const actions = useHostActions(reload)
const { enrollment } = actions

function open(event: Event, h: Host) {
  items.value = actions.menu(h)
  menu.value?.toggle(event)
}
</script>

<template>
  <div class="panel p-3">
    <HostTable ref="table">
      <template v-if="auth.isAdmin" #toolbar>
        <Button label="Add host" icon="pi pi-plus" size="small" @click="enrolling = true" />
      </template>
      <template v-if="auth.isAdmin" #actions="{ host }">
        <Button
          icon="pi pi-ellipsis-v"
          severity="secondary"
          text
          size="small"
          :aria-label="`Actions for ${host.display_name}`"
          aria-haspopup="menu"
          @click="open($event, host)"
        />
      </template>
    </HostTable>
    <Menu ref="menu" :model="items" popup />
    <EnrollDialog
      v-model:visible="enrolling"
      @enrolled="
        (e) => {
          enrollment = e
          reload()
        }
      "
    />
    <TokenDialog :enrollment="enrollment" @close="enrollment = null" />
  </div>
</template>
