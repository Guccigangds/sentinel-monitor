// Contracts of the backend API. Keep in step with docs/api/openapi.yaml.

export type Role = 'admin' | 'viewer'
export type HostState = 'pending' | 'online' | 'offline'
export type Severity = 'info' | 'warning' | 'critical'
export type Operator = 'gt' | 'gte' | 'lt' | 'lte' | 'eq'
export type Aggregation = 'avg' | 'min' | 'max' | 'sum' | 'rate'
export type GroupBy = 'series' | 'host' | 'none'
export type Attributes = Record<string, string>

export interface User {
  id: string
  email: string
  display_name: string
  role: Role
  created_at: string
  last_login_at: string | null
}
export interface Session {
  user: User
  csrf_token: string
  expires_at: string
}
export interface Page<T> {
  items: T[]
  pagination: { page: number; page_size: number; total: number }
}
export interface List<T> {
  items: T[]
}
export interface Host {
  id: string
  display_name: string
  hostname: string
  operating_system: string
  platform_version: string
  architecture: string
  cpu_cores: number
  agent_version: string
  boot_time: string | null
  status: HostState
  last_seen_at: string | null
  created_at: string
  updated_at: string
  cpu_percent: number | null
  memory_percent: number | null
  disk_percent: number | null
  agent_status: 'active' | 'revoked'
  agent_token_prefix: string
  firing_alerts: number
}
export interface Enrollment {
  host_id: string
  display_name: string
  agent_token: string
  token_prefix: string
}
export interface MetricDefinition {
  name: string
  type: 'gauge' | 'counter'
  unit: string
  description: string
  attributes: Record<string, string[]>
  default_filter: Attributes
  alert_only: boolean
  alertable: boolean
}
export interface Point {
  t: string
  v: number
}
export interface Stats {
  current: number
  min: number
  max: number
  avg: number
}
export interface Series {
  host_id: string | null
  host_name: string
  attributes: Attributes
  points: Point[]
  stats: Stats
}
export interface QueryResult {
  metric: string
  unit: string
  aggregation: Aggregation
  group_by: GroupBy
  start: string
  end: string
  step_seconds: number
  series: Series[]
}
export interface LatestSample {
  metric: string
  type: 'gauge' | 'counter'
  unit: string
  attributes: Attributes
  value: number
  timestamp: string
}
export interface Summary {
  hosts_total: number
  hosts_online: number
  hosts_offline: number
  hosts_pending: number
  active_alerts: number
  alerts_by_severity: Record<Severity, number>
  avg_cpu_percent: number | null
  avg_memory_percent: number | null
  disk_total_bytes: number | null
  disk_used_bytes: number | null
  network_receive_bytes_per_second: number | null
  network_transmit_bytes_per_second: number | null
  server_time: string
}
export interface Availability {
  start: string
  end: string
  step_seconds: number
  points: { t: string; reporting: number; total: number }[]
}
export interface AlertRule {
  id: string
  name: string
  description: string
  metric_name: string
  condition_operator: Operator
  threshold: number
  evaluation_window_seconds: number
  severity: Severity
  enabled: boolean
  host_id: string | null
  created_at: string
  updated_at: string
  firing_count: number
  pending_count: number
}
export type AlertRuleInput = Omit<AlertRule, 'id' | 'created_at' | 'updated_at' | 'firing_count' | 'pending_count'>
export interface AlertEvent {
  id: string
  alert_rule_id: string | null
  host_id: string
  host_name: string
  rule_name: string
  metric_name: string
  condition_operator: Operator
  severity: Severity
  attributes: Attributes
  status: 'firing' | 'resolved'
  observed_value: number
  threshold_value: number
  started_at: string
  resolved_at: string | null
  resolution_reason: '' | 'recovered' | 'rule_changed' | 'rule_disabled' | 'rule_deleted'
  last_evaluated_at: string
  acknowledged_at: string | null
  acknowledged_by: string | null
}
export interface Channel {
  id: string
  name: string
  type: 'discord'
  notify_host_status: boolean
  enabled: boolean
  created_at: string
  updated_at: string
  last_delivery_status: 'pending' | 'sent' | 'failed' | null
  last_delivery_error: string | null
  last_delivery_at: string | null
}
export interface ChannelInput {
  name: string
  type: 'discord'
  webhook_url: string
  notify_host_status: boolean
  enabled: boolean
}
export interface SystemInfo {
  version: string
  uptime_seconds: number
  database_version: string
  database_size_bytes: number
  series_count: number
  approx_points: number
  stream_clients: number
  alert_interval_seconds: number
  host_offline_after_seconds: number
  alert_stale_after_seconds: number
}
export interface AuditLog {
  id: number
  occurred_at: string
  actor: string
  action: string
  target_type: string
  target_id: string
  ip_address: string
  details: Record<string, unknown>
}
