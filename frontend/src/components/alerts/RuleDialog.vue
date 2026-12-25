<script setup lang="ts">
import Button from 'primevue/button'
import Dialog from 'primevue/dialog'
import InputNumber from 'primevue/inputnumber'
import InputText from 'primevue/inputtext'
import Select from 'primevue/select'
import Textarea from 'primevue/textarea'
import ToggleSwitch from 'primevue/toggleswitch'
import { computed, reactive, watch } from 'vue'
import FormField from '@/components/common/FormField.vue'
import HostSelect from '@/components/common/HostSelect.vue'
import { useAction } from '@/composables/useAction'
import { api } from '@/services/api'
import { useCatalogStore } from '@/stores/catalog'
import type { AlertRule } from '@/types/api'
import { inputUnit, OPERATORS } from '@/utils/format'
import { emptyRule, fromRule, toInput, validateRule, type RuleForm } from '@/utils/ruleForm'

const visible = defineModel<boolean>('visible', { required: true })
const props = defineProps<{ rule: AlertRule | null }>()
const emit = defineEmits<{ saved: [] }>()
const catalog = useCatalogStore()
const { busy, fields, run } = useAction()
const form = reactive<RuleForm>(emptyRule())

const metrics = computed(() => catalog.metrics.filter((m) => m.alertable))
const definition = computed(() => catalog.find(form.metric_name))
const unit = computed(() => inputUnit(definition.value?.unit ?? ''))

watch(visible, (open) => {
  if (!open) return
  fields.value = {}
  Object.assign(
    form,
    props.rule ? fromRule(props.rule, inputUnit(catalog.find(props.rule.metric_name)?.unit ?? '').factor) : emptyRule(),
  )
})
// A threshold is meaningless for another metric's unit.
function metricChanged() {
  form.threshold = null
}

const SEVERITIES = [
  { label: 'Critical', value: 'critical' },
  { label: 'Warning', value: 'warning' },
  { label: 'Info', value: 'info' },
]
async function submit() {
  const problems = validateRule(form, definition.value?.unit ?? '')
  if (Object.keys(problems).length > 0) {
    fields.value = problems
    return
  }
  const input = toInput(form, unit.value.factor)
  const rule = props.rule
  if (
    await run(
      () => (rule ? api.updateRule(rule.id, input) : api.createRule(input)),
      rule ? 'Rule saved' : 'Rule created',
    )
  ) {
    visible.value = false
    emit('saved')
  }
}
</script>

<template>
  <Dialog
    v-model:visible="visible"
    modal
    :header="rule ? 'Edit rule' : 'New alert rule'"
    class="w-[38rem] max-w-[calc(100vw-2rem)]"
  >
    <form id="rule-form" class="grid gap-4 sm:grid-cols-6" novalidate @submit.prevent="submit">
      <FormField id="rule-name" class="sm:col-span-6" label="Name" :error="fields.name">
        <InputText id="rule-name" v-model="form.name" autofocus fluid maxlength="100" :invalid="!!fields.name" />
      </FormField>
      <FormField
        id="rule-metric"
        class="sm:col-span-4"
        label="Metric"
        :error="fields.metric_name"
        :hint="definition?.description"
      >
        <Select
          v-model="form.metric_name"
          input-id="rule-metric"
          :options="metrics"
          option-label="name"
          option-value="name"
          fluid
          :invalid="!!fields.metric_name"
          @change="metricChanged"
        />
      </FormField>
      <FormField id="rule-host" class="sm:col-span-2" label="Applies to" :error="fields.host_id">
        <HostSelect v-model="form.host_id" input-id="rule-host" fluid />
      </FormField>
      <FormField id="rule-operator" class="sm:col-span-2" label="Condition" :error="fields.condition_operator">
        <Select
          v-model="form.condition_operator"
          input-id="rule-operator"
          :options="OPERATORS"
          option-label="label"
          option-value="value"
          fluid
        />
      </FormField>
      <FormField
        id="rule-threshold"
        class="sm:col-span-2"
        :label="`Threshold (${unit.label})`"
        :error="fields.threshold"
      >
        <InputNumber
          v-model="form.threshold"
          input-id="rule-threshold"
          :max-fraction-digits="3"
          :min="0"
          fluid
          :invalid="!!fields.threshold"
        />
      </FormField>
      <FormField
        id="rule-window"
        class="sm:col-span-2"
        label="For (minutes)"
        :error="fields.evaluation_window_seconds"
        hint="0 fires at once."
      >
        <InputNumber
          v-model="form.window_minutes"
          input-id="rule-window"
          :min="0"
          :max="60"
          :max-fraction-digits="2"
          fluid
          :invalid="!!fields.evaluation_window_seconds"
        />
      </FormField>
      <FormField id="rule-severity" class="sm:col-span-3" label="Severity" :error="fields.severity">
        <Select
          v-model="form.severity"
          input-id="rule-severity"
          :options="SEVERITIES"
          option-label="label"
          option-value="value"
          fluid
        />
      </FormField>
      <FormField id="rule-enabled" class="sm:col-span-3" label="Enabled"
        ><ToggleSwitch v-model="form.enabled" input-id="rule-enabled"
      /></FormField>
      <FormField id="rule-description" class="sm:col-span-6" label="Description (optional)" :error="fields.description">
        <Textarea id="rule-description" v-model="form.description" rows="2" fluid maxlength="1000" />
      </FormField>
    </form>
    <template #footer>
      <Button label="Cancel" severity="secondary" text @click="visible = false" />
      <Button type="submit" form="rule-form" :label="rule ? 'Save rule' : 'Create rule'" :loading="busy" />
    </template>
  </Dialog>
</template>
