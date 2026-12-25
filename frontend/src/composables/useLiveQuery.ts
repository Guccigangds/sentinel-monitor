import { onScopeDispose, ref, shallowRef, watch, type Ref, type ShallowRef } from 'vue'
import { isAbort } from '@/services/http'
import { useLiveStore, type Topic } from '@/stores/live'

export interface LiveQuery<T> {
  data: ShallowRef<T | null>
  error: ShallowRef<unknown>
  /** True until the first answer; later refreshes keep the previous data. */
  loading: Ref<boolean>
  reload: () => Promise<void>
}

/**
 * Fetches when `key` changes and again whenever one of the topics ticks. Live
 * refreshes are throttled and pause while the tab is hidden. A newer request
 * cancels an older one, so answers never arrive out of order.
 */
export function useLiveQuery<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  options: { key?: () => unknown; topics?: Topic[]; minInterval?: () => number } = {},
): LiveQuery<T> {
  const live = useLiveStore()
  const data = shallowRef<T | null>(null)
  const error = shallowRef<unknown>(null)
  const loading = ref(true)
  let controller: AbortController | null = null
  let lastStart = 0
  let stale = false // a tick arrived while the tab was hidden
  let again = false // a tick arrived while a request was running

  async function reload() {
    controller?.abort()
    const mine = (controller = new AbortController())
    lastStart = Date.now()
    stale = again = false
    try {
      const result = await fetcher(mine.signal)
      if (controller !== mine) return
      data.value = result
      error.value = null
    } catch (e) {
      if (controller !== mine || isAbort(e)) return
      error.value = e
    }
    loading.value = false
    controller = null
    if (again) refresh()
  }

  function refresh() {
    if (document.hidden) {
      stale = true
      return
    }
    if (controller) {
      again = true // let it finish instead of restarting it on every tick
      return
    }
    if (Date.now() - lastStart < (options.minInterval?.() ?? 0)) return
    void reload()
  }
  function onVisible() {
    if (!document.hidden && stale) refresh()
  }

  watch(
    () => options.key?.(),
    () => {
      loading.value = true
      void reload()
    },
    { immediate: true },
  )
  watch(() => (options.topics ?? []).map((t) => live.ticks[t]), refresh)
  document.addEventListener('visibilitychange', onVisible)
  onScopeDispose(() => {
    document.removeEventListener('visibilitychange', onVisible)
    controller?.abort()
    controller = null
  })

  return { data, error, loading, reload }
}
