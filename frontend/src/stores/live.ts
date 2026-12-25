import { computed, reactive, ref } from 'vue'
import { defineStore } from 'pinia'
import { buildUrl } from '@/services/http'

export type Topic = 'metrics' | 'hosts' | 'alerts'

export const POLL_INTERVAL = 15_000
const RECONNECT_MIN = 5_000
const RECONNECT_MAX = 60_000

/**
 * Tells views when to refetch. Server-sent events drive it; while the stream is
 * down a timer takes over, so the dashboard keeps updating either way.
 */
export const useLiveStore = defineStore('live', () => {
  const ticks = reactive<Record<Topic, number>>({ metrics: 0, hosts: 0, alerts: 0 })
  const connected = ref(false)
  const mode = computed(() => (connected.value ? 'live' : 'polling'))

  let source: EventSource | null = null
  let pollTimer: ReturnType<typeof setInterval> | undefined
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let failures = 0

  function bumpAll() {
    ticks.metrics++
    ticks.hosts++
    ticks.alerts++
  }

  function startPolling() {
    pollTimer ??= setInterval(bumpAll, POLL_INTERVAL)
  }
  function stopPolling() {
    clearInterval(pollTimer)
    pollTimer = undefined
  }

  function open() {
    source = new EventSource(buildUrl('/events/stream'))
    source.addEventListener('ready', () => {
      connected.value = true
      failures = 0
      stopPolling()
      bumpAll() // catch up on whatever happened while disconnected
    })
    source.addEventListener('metrics.updated', () => ticks.metrics++)
    source.addEventListener('host.status', () => ticks.hosts++)
    source.addEventListener('hosts.changed', () => ticks.hosts++)
    source.addEventListener('alert.changed', () => ticks.alerts++)
    source.onerror = () => {
      connected.value = false
      startPolling()
      // The browser reconnects by itself unless the server refused the stream.
      if (source?.readyState !== EventSource.CLOSED) return
      source = null
      clearTimeout(retryTimer)
      retryTimer = setTimeout(open, Math.min(RECONNECT_MIN * 2 ** failures++, RECONNECT_MAX))
    }
  }

  function start() {
    if (source || retryTimer) return
    startPolling()
    open()
  }

  function stop() {
    source?.close()
    source = null
    connected.value = false
    clearTimeout(retryTimer)
    retryTimer = undefined
    failures = 0
    stopPolling()
  }

  return { ticks, connected, mode, start, stop, refresh: bumpAll }
})
