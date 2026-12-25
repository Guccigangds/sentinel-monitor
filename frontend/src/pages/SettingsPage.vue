<script setup lang="ts">
import Tab from 'primevue/tab'
import TabList from 'primevue/tablist'
import TabPanel from 'primevue/tabpanel'
import TabPanels from 'primevue/tabpanels'
import Tabs from 'primevue/tabs'
import ChannelsPanel from '@/components/settings/ChannelsPanel.vue'
import ProfilePanel from '@/components/settings/ProfilePanel.vue'
import SystemPanel from '@/components/settings/SystemPanel.vue'
import UsersPanel from '@/components/settings/UsersPanel.vue'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
</script>

<template>
  <Tabs value="profile" lazy>
    <TabList>
      <Tab value="profile">Profile and security</Tab>
      <Tab v-if="auth.isAdmin" value="notifications">Notifications</Tab>
      <Tab value="system">Retention and system</Tab>
      <Tab v-if="auth.isAdmin" value="users">Users and audit</Tab>
    </TabList>
    <TabPanels class="!bg-transparent !px-0">
      <TabPanel value="profile"><ProfilePanel /></TabPanel>
      <TabPanel v-if="auth.isAdmin" value="notifications"><ChannelsPanel /></TabPanel>
      <TabPanel value="system"><SystemPanel /></TabPanel>
      <TabPanel v-if="auth.isAdmin" value="users"><UsersPanel /></TabPanel>
    </TabPanels>
  </Tabs>
</template>
