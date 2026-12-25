import type {
  Aggregation,
  AlertEvent,
  AlertRule,
  AlertRuleInput,
  Attributes,
  AuditLog,
  Availability,
  Channel,
  ChannelInput,
  Enrollment,
  GroupBy,
  Host,
  LatestSample,
  List,
  MetricDefinition,
  Page,
  QueryResult,
  Role,
  Session,
  Summary,
  SystemInfo,
  User,
} from '@/types/api'
import { request, type Query } from './http'

type Signal = AbortSignal | undefined

export interface TimeRange {
  start: Date
  end: Date
}
export interface MetricQuery extends TimeRange {
  metric: string
  hostId?: string | null
  agg?: Aggregation
  groupBy?: GroupBy
  attributes?: Attributes
}

const iso = (r: TimeRange) => ({ start: r.start.toISOString(), end: r.end.toISOString() })

function metricParams(q: MetricQuery): Query {
  const params: Query = { metric: q.metric, agg: q.agg, group_by: q.groupBy, ...iso(q) }
  for (const [k, v] of Object.entries(q.attributes ?? {})) params[`attr[${k}]`] = v
  return params
}

export const api = {
  setupStatus: () => request<{ setup_required: boolean }>('GET', '/setup'),
  setup: (body: { setup_token: string; email: string; display_name: string; password: string }) =>
    request<{ user: User }>('POST', '/setup', { body }),
  login: (email: string, password: string) => request<Session>('POST', '/auth/login', { body: { email, password } }),
  logout: () => request<void>('POST', '/auth/logout'),
  me: () => request<Session>('GET', '/auth/me'),
  updateProfile: (display_name: string) => request<{ user: User }>('PUT', '/auth/profile', { body: { display_name } }),
  changePassword: (current_password: string, new_password: string) =>
    request<void>('POST', '/auth/password', { body: { current_password, new_password } }),

  users: (signal?: Signal) => request<List<User>>('GET', '/users', { signal }),
  createUser: (body: { email: string; display_name: string; password: string; role: Role }) =>
    request<User>('POST', '/users', { body }),
  deleteUser: (id: string) => request<void>('DELETE', `/users/${id}`),

  hosts: (query: Query, signal?: Signal) => request<Page<Host>>('GET', '/hosts', { query, signal }),
  host: (id: string, signal?: Signal) => request<Host>('GET', `/hosts/${id}`, { signal }),
  enrollHost: (display_name: string) => request<Enrollment>('POST', '/hosts/enroll', { body: { display_name } }),
  rotateAgent: (id: string) => request<Enrollment>('POST', `/hosts/${id}/agent/rotate`),
  revokeAgent: (id: string) => request<void>('POST', `/hosts/${id}/agent/revoke`),
  deleteHost: (id: string) => request<void>('DELETE', `/hosts/${id}`),

  catalog: () => request<List<MetricDefinition>>('GET', '/metrics/catalog'),
  summary: (signal?: Signal) => request<Summary>('GET', '/metrics/summary', { signal }),
  query: (q: MetricQuery, signal?: Signal) =>
    q.hostId
      ? request<QueryResult>('GET', `/hosts/${q.hostId}/metrics`, { query: metricParams(q), signal })
      : request<QueryResult>('GET', '/metrics/query', { query: metricParams(q), signal }),
  snapshot: (id: string, signal?: Signal) => request<List<LatestSample>>('GET', `/metrics/hosts/${id}`, { signal }),
  availability: (r: TimeRange, signal?: Signal) =>
    request<Availability>('GET', '/metrics/availability', { query: iso(r), signal }),

  alertEvents: (query: Query, signal?: Signal) => request<Page<AlertEvent>>('GET', '/alerts/events', { query, signal }),
  acknowledge: (id: string) => request<AlertEvent>('POST', `/alerts/events/${id}/acknowledge`),
  rules: (signal?: Signal) => request<List<AlertRule>>('GET', '/alerts/rules', { signal }),
  createRule: (body: AlertRuleInput) => request<AlertRule>('POST', '/alerts/rules', { body }),
  updateRule: (id: string, body: AlertRuleInput) => request<AlertRule>('PUT', `/alerts/rules/${id}`, { body }),
  deleteRule: (id: string) => request<void>('DELETE', `/alerts/rules/${id}`),

  channels: (signal?: Signal) => request<List<Channel>>('GET', '/notifications/channels', { signal }),
  createChannel: (body: ChannelInput) => request<Channel>('POST', '/notifications/channels', { body }),
  updateChannel: (id: string, body: ChannelInput) => request<Channel>('PUT', `/notifications/channels/${id}`, { body }),
  deleteChannel: (id: string) => request<void>('DELETE', `/notifications/channels/${id}`),
  testChannel: (id: string) => request<void>('POST', `/notifications/channels/${id}/test`),

  retention: (signal?: Signal) => request<{ raw_days: number }>('GET', '/settings/retention', { signal }),
  setRetention: (raw_days: number) =>
    request<{ raw_days: number }>('PUT', '/settings/retention', { body: { raw_days } }),
  systemInfo: (signal?: Signal) => request<SystemInfo>('GET', '/system/info', { signal }),
  auditLogs: (query: Query, signal?: Signal) => request<Page<AuditLog>>('GET', '/audit-logs', { query, signal }),
}
