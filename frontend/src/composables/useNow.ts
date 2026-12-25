import { onScopeDispose, ref } from 'vue'

/** A clock for relative times such as "12 s ago". */
export function useNow(interval = 1000) {
  const now = ref(Date.now())
  const timer = setInterval(() => (now.value = Date.now()), interval)
  onScopeDispose(() => clearInterval(timer))
  return now
}
