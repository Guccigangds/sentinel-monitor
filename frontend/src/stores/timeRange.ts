import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import type { TimeRange } from '@/services/api'

export const PRESETS = [
  { label: 'Last 15 minutes', value: '15m', minutes: 15 },
  { label: 'Last hour', value: '1h', minutes: 60 },
  { label: 'Last 6 hours', value: '6h', minutes: 360 },
  { label: 'Last 24 hours', value: '24h', minutes: 1440 },
  { label: 'Last 7 days', value: '7d', minutes: 10080 },
] as const

export type PresetValue = (typeof PRESETS)[number]['value']
export const MAX_RANGE_DAYS = 31

export const useTimeRangeStore = defineStore('timeRange', () => {
  const preset = ref<PresetValue | 'custom'>('1h')
  const custom = ref<TimeRange | null>(null)

  /** Changes whenever the user picks another range. */
  const key = computed(() =>
    preset.value === 'custom' && custom.value
      ? `${custom.value.start.getTime()}-${custom.value.end.getTime()}`
      : preset.value,
  )
  const minutes = computed(() =>
    preset.value === 'custom' && custom.value
      ? (custom.value.end.getTime() - custom.value.start.getTime()) / 60_000
      : (PRESETS.find((p) => p.value === preset.value)?.minutes ?? 60),
  )

  /** Presets slide with the clock, so resolve them at request time. */
  function resolve(now = new Date()): TimeRange {
    if (preset.value === 'custom' && custom.value) return custom.value
    return { start: new Date(now.getTime() - minutes.value * 60_000), end: now }
  }

  /** Returns a problem to show, or an empty string on success. */
  function setCustom(start: Date | null, end: Date | null): string {
    if (!start || !end) return 'Choose a start and an end.'
    if (end <= start) return 'The end must be after the start.'
    if (end.getTime() - start.getTime() > MAX_RANGE_DAYS * 86_400_000) return `Choose at most ${MAX_RANGE_DAYS} days.`
    custom.value = { start, end }
    preset.value = 'custom'
    return ''
  }

  return { preset, custom, key, minutes, resolve, setCustom }
})
