import type { AlertRule, AlertRuleInput, Operator, Severity } from '@/types/api'

export interface RuleForm {
  name: string
  description: string
  metric_name: string
  condition_operator: Operator
  threshold: number | null
  window_minutes: number | null
  severity: Severity
  enabled: boolean
  host_id: string | null
}

export const emptyRule = (): RuleForm => ({
  name: '',
  description: '',
  metric_name: 'system.cpu.utilization',
  condition_operator: 'gt',
  threshold: 90,
  window_minutes: 5,
  severity: 'warning',
  enabled: true,
  host_id: null,
})

export function fromRule(r: AlertRule, factor: number): RuleForm {
  return {
    name: r.name,
    description: r.description,
    metric_name: r.metric_name,
    condition_operator: r.condition_operator,
    threshold: r.threshold / factor,
    window_minutes: r.evaluation_window_seconds / 60,
    severity: r.severity,
    enabled: r.enabled,
    host_id: r.host_id,
  }
}

export function toInput(f: RuleForm, factor: number): AlertRuleInput {
  const { threshold, window_minutes, ...rest } = f
  return {
    ...rest,
    name: f.name.trim(),
    description: f.description.trim(),
    threshold: (threshold ?? 0) * factor,
    evaluation_window_seconds: Math.round((window_minutes ?? 0) * 60),
  }
}

/** Mirrors the server's checks; the server remains authoritative. */
export function validateRule(f: RuleForm, unit: string): Record<string, string> {
  const e: Record<string, string> = {}
  if (!f.name.trim()) e.name = 'Enter a name.'
  if (!f.metric_name) e.metric_name = 'Choose a metric.'
  if (f.threshold === null) e.threshold = 'Enter a number.'
  else if (f.threshold < 0) e.threshold = 'Must not be negative.'
  else if (unit === '%' && f.threshold > 100) e.threshold = 'Must be at most 100.'
  if (f.window_minutes === null || f.window_minutes < 0 || f.window_minutes > 60)
    e.evaluation_window_seconds = 'Enter 0 to 60 minutes.'
  return e
}
