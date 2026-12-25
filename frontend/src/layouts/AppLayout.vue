<script setup lang="ts">
import Button from 'primevue/button'
import Drawer from 'primevue/drawer'
import Menu from 'primevue/menu'
import { computed, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import SentinelLogo from '@/components/common/SentinelLogo.vue'
import TimeRangePicker from '@/components/common/TimeRangePicker.vue'
import { useAction } from '@/composables/useAction'
import { useLiveQuery } from '@/composables/useLiveQuery'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useLiveStore } from '@/stores/live'
import { useUiStore } from '@/stores/ui'
import { pageTitleKey } from './pageTitle'
import NavMenu from './NavMenu.vue'

const auth = useAuthStore()
const live = useLiveStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { run } = useAction()
const drawer = ref(false)
const userMenu = ref<InstanceType<typeof Menu>>()

onMounted(live.start)
onBeforeUnmount(live.stop)

const { data: firing } = useLiveQuery((s) => api.alertEvents({ status: 'firing', page_size: 1 }, s), {
  topics: ['alerts'],
})
const activeAlerts = computed(() => firing.value?.pagination.total ?? 0)

// Pages may replace the static route title, e.g. with a host name.
const override = ref('')
provide(pageTitleKey, override)
watch(
  () => route.fullPath,
  () => (override.value = ''),
  { flush: 'sync' },
)
const title = computed(() => override.value || route.meta.title)
const PARENTS: Record<string, { label: string; to: string }> = {
  host: { label: 'Hosts', to: '/hosts' },
  'alert-rules': { label: 'Alerts', to: '/alerts' },
}
const parent = computed(() => PARENTS[String(route.name)])

const userItems = [
  { label: 'Settings', icon: 'pi pi-cog', command: () => void router.push('/settings') },
  {
    label: 'Sign out',
    icon: 'pi pi-sign-out',
    command: () => void run(auth.logout).then((ok) => void (ok && router.push('/login'))),
  },
]
</script>

<template>
  <a href="#content" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:bg-panel focus:p-2"
    >Skip to content</a
  >
  <div class="flex min-h-screen">
    <aside
      :class="[
        'sticky top-0 hidden h-screen shrink-0 flex-col border-r border-line bg-panel lg:flex',
        ui.collapsed ? 'w-14' : 'w-52',
      ]"
    >
      <RouterLink
        to="/dashboard"
        class="flex h-13 items-center gap-2 border-b border-line px-3.5 font-semibold"
        aria-label="Sentinel, overview"
      >
        <SentinelLogo /><span v-if="!ui.collapsed">Sentinel</span>
      </RouterLink>
      <NavMenu :collapsed="ui.collapsed" />
      <div class="mt-auto flex flex-col gap-1 border-t border-line p-2">
        <div v-if="!ui.collapsed" class="px-2 py-1">
          <div class="truncate font-medium">{{ auth.user?.display_name }}</div>
          <div class="truncate text-ink-3">{{ auth.isAdmin ? 'Administrator' : 'Viewer' }}</div>
        </div>
        <div :class="['flex', ui.collapsed ? 'flex-col items-center' : 'justify-between']">
          <Button
            v-tooltip.right="ui.dark ? 'Light theme' : 'Dark theme'"
            :icon="ui.dark ? 'pi pi-sun' : 'pi pi-moon'"
            :aria-label="ui.dark ? 'Switch to light theme' : 'Switch to dark theme'"
            severity="secondary"
            text
            @click="ui.dark = !ui.dark"
          />
          <Button
            v-tooltip.right="ui.collapsed ? 'Expand' : 'Collapse'"
            :icon="ui.collapsed ? 'pi pi-angle-double-right' : 'pi pi-angle-double-left'"
            :aria-label="ui.collapsed ? 'Expand sidebar' : 'Collapse sidebar'"
            :aria-expanded="!ui.collapsed"
            severity="secondary"
            text
            @click="ui.collapsed = !ui.collapsed"
          />
        </div>
      </div>
    </aside>
    <Drawer v-model:visible="drawer" header="Sentinel" class="!w-60">
      <NavMenu @navigate="drawer = false" />
      <Button
        :label="ui.dark ? 'Light theme' : 'Dark theme'"
        :icon="ui.dark ? 'pi pi-sun' : 'pi pi-moon'"
        severity="secondary"
        text
        @click="ui.dark = !ui.dark"
      />
    </Drawer>

    <div class="flex min-w-0 flex-1 flex-col">
      <header
        class="sticky top-0 z-10 flex min-h-13 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line bg-panel px-3 py-1.5"
      >
        <Button
          class="lg:!hidden"
          icon="pi pi-bars"
          severity="secondary"
          text
          aria-label="Open navigation"
          @click="drawer = true"
        />
        <div class="flex min-w-0 items-center gap-1.5">
          <nav v-if="parent" aria-label="Breadcrumb" class="flex items-center gap-1.5 text-ink-2">
            <RouterLink :to="parent.to" class="hover:underline">{{ parent.label }}</RouterLink>
            <i class="pi pi-angle-right text-xs text-ink-3" aria-hidden="true" />
          </nav>
          <h1 class="truncate text-base font-semibold">{{ title }}</h1>
        </div>
        <div class="ml-auto flex items-center gap-1">
          <TimeRangePicker v-if="!route.meta.noTimeRange" />
          <Button
            v-tooltip.bottom="
              live.connected ? 'Live updates on. Refresh now' : 'Live updates unavailable, polling. Refresh now'
            "
            :label="live.connected ? 'Live' : 'Polling'"
            :icon="live.connected ? 'pi pi-refresh' : 'pi pi-clock'"
            severity="secondary"
            text
            size="small"
            data-testid="refresh"
            @click="live.refresh()"
          />
          <Button
            as="router-link"
            to="/alerts"
            severity="secondary"
            text
            size="small"
            :aria-label="`${activeAlerts} active alerts`"
          >
            <i :class="['pi pi-bell', { 'text-crit': activeAlerts > 0 }]" aria-hidden="true" />
            <span v-if="activeAlerts > 0" class="font-semibold tabular-nums">{{ activeAlerts }}</span>
          </Button>
          <Button
            icon="pi pi-user"
            severity="secondary"
            text
            size="small"
            aria-label="User menu"
            aria-haspopup="menu"
            @click="userMenu?.toggle($event)"
          />
          <Menu ref="userMenu" :model="userItems" popup />
        </div>
      </header>
      <main id="content" tabindex="-1" class="min-w-0 flex-1 p-3 outline-none lg:p-4">
        <RouterView :key="route.path" />
      </main>
    </div>
  </div>
</template>
