import { ref } from 'vue'
import { useToast } from 'primevue/usetoast'
import { ApiError, errorMessage } from '@/services/http'

/** Runs a change with a busy flag, field errors and toast feedback. */
export function useAction() {
  const toast = useToast()
  const busy = ref(false)
  const fields = ref<Record<string, string>>({})

  async function run(action: () => Promise<unknown>, success?: string): Promise<boolean> {
    if (busy.value) return false
    busy.value = true
    fields.value = {}
    try {
      await action()
      if (success) toast.add({ severity: 'success', summary: success, life: 3500 })
      return true
    } catch (e) {
      if (e instanceof ApiError && Object.keys(e.fields).length > 0) fields.value = e.fields
      else toast.add({ severity: 'error', summary: 'That did not work', detail: errorMessage(e), life: 8000 })
      return false
    } finally {
      busy.value = false
    }
  }
  return { busy, fields, run }
}
