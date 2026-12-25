<script setup lang="ts">
import Button from 'primevue/button'
import DatePicker from 'primevue/datepicker'
import Popover from 'primevue/popover'
import Select from 'primevue/select'
import { computed, ref } from 'vue'
import { PRESETS, useTimeRangeStore } from '@/stores/timeRange'

const range = useTimeRangeStore()
const popover = ref<InstanceType<typeof Popover>>()
const start = ref<Date | null>(null)
const end = ref<Date | null>(null)
const problem = ref('')

const options = computed(() => {
  const c = range.custom
  const f = (d: Date) => d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })
  return [
    ...PRESETS.map(({ label, value }) => ({ label, value: value })),
    ...(range.preset === 'custom' && c ? [{ label: `${f(c.start)} – ${f(c.end)}`, value: 'custom' }] : []),
  ]
})

function openCustom(event: Event) {
  const r = range.resolve()
  start.value = r.start
  end.value = r.end
  problem.value = ''
  popover.value?.toggle(event)
}
function apply() {
  problem.value = range.setCustom(start.value, end.value)
  if (!problem.value) popover.value?.hide()
}
</script>

<template>
  <div class="flex items-center gap-1">
    <Select
      v-model="range.preset"
      :options="options"
      option-label="label"
      option-value="value"
      aria-label="Time range"
      size="small"
    />
    <Button
      v-tooltip.bottom="'Custom range'"
      icon="pi pi-calendar"
      severity="secondary"
      text
      size="small"
      aria-label="Custom time range"
      @click="openCustom"
    />
    <Popover ref="popover">
      <form class="flex w-64 flex-col gap-3" @submit.prevent="apply">
        <div>
          <label class="field-label" for="range-start">From</label>
          <DatePicker v-model="start" input-id="range-start" show-time hour-format="24" fluid />
        </div>
        <div>
          <label class="field-label" for="range-end">To</label>
          <DatePicker v-model="end" input-id="range-end" show-time hour-format="24" fluid />
        </div>
        <p v-if="problem" class="field-error" role="alert">{{ problem }}</p>
        <Button type="submit" label="Apply range" size="small" />
      </form>
    </Popover>
  </div>
</template>
