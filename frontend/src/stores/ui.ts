import { ref, watchEffect } from 'vue'
import { defineStore } from 'pinia'

// Display preferences only; nothing sensitive is stored in the browser.
function load(key: string, fallback: string): string {
  try {
    return localStorage.getItem(key) ?? fallback
  } catch {
    return fallback
  }
}
function save(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Storage may be blocked; the preference then lasts for this page only.
  }
}

export const useUiStore = defineStore('ui', () => {
  const dark = ref(load('sentinel.theme', 'dark') !== 'light')
  const collapsed = ref(load('sentinel.sidebar', 'open') === 'collapsed')

  watchEffect(() => {
    document.documentElement.classList.toggle('dark', dark.value)
    save('sentinel.theme', dark.value ? 'dark' : 'light')
  })
  watchEffect(() => save('sentinel.sidebar', collapsed.value ? 'collapsed' : 'open'))

  return { dark, collapsed }
})
