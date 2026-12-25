import { createPinia } from 'pinia'
import PrimeVue from 'primevue/config'
import ConfirmationService from 'primevue/confirmationservice'
import ToastService from 'primevue/toastservice'
import Tooltip from 'primevue/tooltip'
import { createApp } from 'vue'
import App from './App.vue'
import './assets/main.css'
import { createAppRouter } from './router'
import { setUnauthorizedHandler } from './services/http'
import { useAuthStore } from './stores/auth'
import { SentinelPreset } from './utils/theme'

const app = createApp(App)
app.use(createPinia())
const router = createAppRouter()

setUnauthorizedHandler(() => {
  const auth = useAuthStore()
  if (!auth.user) return // expected while probing for a session
  auth.clear()
  void router.push({ name: 'login', query: { next: router.currentRoute.value.fullPath, expired: '1' } })
})

app.use(router)
app.use(PrimeVue, {
  theme: {
    preset: SentinelPreset,
    options: {
      darkModeSelector: '.dark',
      cssLayer: { name: 'primevue', order: 'theme, base, primevue, components, utilities' },
    },
  },
})
app.use(ToastService)
app.use(ConfirmationService)
app.directive('tooltip', Tooltip)
app.mount('#app')
