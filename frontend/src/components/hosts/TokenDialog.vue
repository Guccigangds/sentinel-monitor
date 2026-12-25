<script setup lang="ts">
import Button from 'primevue/button'
import Dialog from 'primevue/dialog'
import Message from 'primevue/message'
import Tab from 'primevue/tab'
import TabList from 'primevue/tablist'
import TabPanel from 'primevue/tabpanel'
import TabPanels from 'primevue/tabpanels'
import Tabs from 'primevue/tabs'
import { useToast } from 'primevue/usetoast'
import { computed } from 'vue'
import type { Enrollment } from '@/types/api'

const props = defineProps<{ enrollment: Enrollment | null }>()
const emit = defineEmits<{ close: [] }>()
const toast = useToast()

const server = window.location.origin
const token = computed(() => props.enrollment?.agent_token ?? '')
const commands = computed(() => ({
  linux: `export AGENT_SERVER_URL=${server}\nexport AGENT_TOKEN=${token.value}\n./sentinel-agent`,
  windows: `$env:AGENT_SERVER_URL = "${server}"\n$env:AGENT_TOKEN = "${token.value}"\n.\\sentinel-agent.exe`,
}))
async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.add({ severity: 'success', summary: 'Copied', life: 1500 })
  } catch {
    // Browsers only allow clipboard access over HTTPS or on localhost.
    toast.add({
      severity: 'warn',
      summary: 'Copying is blocked here',
      detail: 'Select the text and copy it manually.',
      life: 5000,
    })
  }
}
</script>

<template>
  <Dialog
    :visible="enrollment !== null"
    modal
    :header="`Agent token for ${enrollment?.display_name ?? ''}`"
    class="w-[44rem] max-w-[calc(100vw-2rem)]"
    :dismissable-mask="false"
    @update:visible="emit('close')"
  >
    <div class="flex flex-col gap-4">
      <Message severity="warn" :closable="false">
        This token is shown once. Store it now; if it is lost, rotate it to get a new one.
      </Message>
      <div class="flex items-center gap-2">
        <code
          data-testid="agent-token"
          class="min-w-0 flex-1 rounded border border-line bg-raised p-2 break-all select-all"
          >{{ token }}</code
        >
        <Button icon="pi pi-copy" severity="secondary" aria-label="Copy token" @click="copy(token)" />
      </div>
      <div>
        <h3 class="mb-1 font-semibold">Start the agent on the machine</h3>
        <Tabs value="linux">
          <TabList>
            <Tab value="linux">Linux</Tab>
            <Tab value="windows">Windows</Tab>
          </TabList>
          <TabPanels>
            <TabPanel v-for="(command, os) in commands" :key="os" :value="os">
              <div class="flex items-start gap-2">
                <pre class="min-w-0 flex-1 overflow-x-auto rounded border border-line bg-raised p-2 text-[0.86rem]">{{
                  command
                }}</pre>
                <Button
                  icon="pi pi-copy"
                  severity="secondary"
                  :aria-label="`Copy ${os} commands`"
                  @click="copy(command)"
                />
              </div>
            </TabPanel>
          </TabPanels>
        </Tabs>
        <p class="text-ink-2">See the agent README for building the agent and running it as a service.</p>
      </div>
    </div>
    <template #footer><Button label="I have stored the token" @click="emit('close')" /></template>
  </Dialog>
</template>
