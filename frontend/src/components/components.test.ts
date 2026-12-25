import { flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { apiError, mockApi, mountWithApp } from '@/test-utils'
import LoginPage from '@/pages/LoginPage.vue'
import type { Host, MetricDefinition } from '@/types/api'
import AlertTable from './alerts/AlertTable.vue'
import RuleDialog from './alerts/RuleDialog.vue'
import StatusBadge from './common/StatusBadge.vue'
import SummaryTiles from './dashboard/SummaryTiles.vue'
import HostTable from './hosts/HostTable.vue'
import ChartPanel from './metrics/ChartPanel.vue'

const host: Host = {
  id: 'h1',
  display_name: 'web-1',
  hostname: 'web-1.local',
  operating_system: 'debian',
  platform_version: '13',
  architecture: 'amd64',
  cpu_cores: 4,
  agent_version: '1',
  boot_time: null,
  status: 'online',
  last_seen_at: new Date().toISOString(),
  created_at: '',
  updated_at: '',
  cpu_percent: 42.25,
  memory_percent: null,
  disk_percent: 95,
  agent_status: 'active',
  agent_token_prefix: 'snt_ab',
  firing_alerts: 0,
}
const page = (items: unknown[]) => ({ body: { items, pagination: { page: 1, page_size: 25, total: items.length } } })
const cpu = {
  name: 'system.cpu.utilization',
  type: 'gauge',
  unit: '%',
  description: 'CPU',
  alertable: true,
} as MetricDefinition

it('names every status in text, not just colour', async () => {
  const { wrapper } = await mountWithApp(StatusBadge, { props: { value: 'offline' } })
  expect(wrapper.text()).toBe('Offline')
})

it('shows hosts with missing readings as missing', async () => {
  mockApi({ 'GET /hosts': () => page([host]) })
  const { wrapper } = await mountWithApp(HostTable)
  const text = wrapper.text()
  expect(text).toContain('web-1.local')
  expect(text).toContain('42.3%')
  expect(wrapper.find('[aria-label="web-1 memory: no data"]').exists()).toBe(true)
})

it('searches on the server after a pause', async () => {
  const calls = mockApi({ 'GET /hosts': () => page([]) })
  const { wrapper } = await mountWithApp(HostTable)
  expect(wrapper.text()).toContain('No hosts yet')
  vi.useFakeTimers()
  await wrapper.find('input[aria-label="Search hosts"]').setValue('we')
  await wrapper.find('input[aria-label="Search hosts"]').setValue('web')
  vi.advanceTimersByTime(300)
  vi.useRealTimers()
  await flushPromises()
  expect(calls.map((c) => c.query.get('search'))).toEqual([null, 'web'])
  expect(wrapper.text()).toContain('No host matches')
})

it('offers a retry after a failed load', async () => {
  let fail = true
  mockApi({ 'GET /hosts': () => (fail ? apiError(503, 'timeout', 'Too slow') : page([host])) })
  const { wrapper } = await mountWithApp(HostTable)
  expect(wrapper.find('[role="alert"]').text()).toContain('Too slow')
  fail = false
  await wrapper.find('[role="alert"] button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('web-1')
})

it('distinguishes loading, empty, failed and stale charts', async () => {
  const props = { title: 'CPU', data: null, loading: true, error: null as unknown }
  const { wrapper } = await mountWithApp(ChartPanel, {
    props,
    global: { stubs: { TimeSeriesChart: { template: '<b>chart</b>' } } },
  })
  expect(wrapper.find('.p-skeleton').exists()).toBe(true)
  await wrapper.setProps({ loading: false, error: new Error('x') })
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  const data = { series: [], unit: '%', stepSeconds: 5, start: '', end: '' }
  await wrapper.setProps({ error: null, data })
  expect(wrapper.text()).toContain('No samples in this time range')
  const full = { ...data, series: [{ name: 'web', points: [{ t: '2026-01-01T00:00:00Z', v: 12.5 }] }] }
  await wrapper.setProps({ data: full, error: new Error('x') })
  expect(wrapper.find('[aria-label^="The last refresh failed"]').exists()).toBe(true)
  await wrapper.find('button[aria-label="Show table: CPU"]').trigger('click')
  expect(wrapper.find('table').text()).toContain('12.5%')
})

it('shows no value instead of zero when nothing reports', async () => {
  const { wrapper } = await mountWithApp(SummaryTiles, {
    props: {
      summary: {
        hosts_total: 1,
        hosts_online: 0,
        hosts_offline: 1,
        hosts_pending: 0,
        active_alerts: 0,
        alerts_by_severity: { critical: 0, warning: 0, info: 0 },
        avg_cpu_percent: null,
        avg_memory_percent: null,
        disk_total_bytes: null,
        disk_used_bytes: null,
        network_receive_bytes_per_second: null,
        network_transmit_bytes_per_second: null,
        server_time: '',
      },
    },
  })
  expect(wrapper.text()).toContain('Average CPU–')
  expect(wrapper.text()).not.toContain('0.0%')
})

it('validates a rule in the browser, then shows server errors by field', async () => {
  const calls = mockApi({
    'GET /metrics/catalog': () => ({ body: { items: [cpu] } }),
    'GET /hosts': () => page([]),
    'POST /alerts/rules': () => apiError(422, 'validation_failed', 'x', { name: 'Name is reserved.' }),
  })
  const { wrapper } = await mountWithApp(RuleDialog, { props: { visible: false, rule: null } })
  const { useCatalogStore } = await import('@/stores/catalog')
  await useCatalogStore().load()
  await wrapper.setProps({ visible: true })
  await flushPromises()
  const form = document.querySelector<HTMLFormElement>('#rule-form')!
  const submit = async () => {
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
  }
  await submit()
  expect(form.textContent).toContain('Enter a name.')
  expect(calls.some((c) => c.method === 'POST')).toBe(false)

  const name = document.querySelector<HTMLInputElement>('#rule-name')!
  name.value = 'High CPU'
  name.dispatchEvent(new Event('input'))
  await submit()
  expect(calls.at(-1)?.body).toMatchObject({
    name: 'High CPU',
    threshold: 90,
    evaluation_window_seconds: 300,
    host_id: null,
  })
  expect(form.textContent).toContain('Name is reserved.')
})

it('lets only administrators acknowledge', async () => {
  const event = {
    id: 'e1',
    host_id: 'h1',
    host_name: 'web-1',
    rule_name: 'High CPU',
    metric_name: cpu.name,
    condition_operator: 'gt',
    severity: 'critical',
    attributes: {},
    status: 'firing',
    observed_value: 95,
    threshold_value: 90,
    started_at: new Date().toISOString(),
    resolved_at: null,
    resolution_reason: '',
    acknowledged_at: null,
    acknowledged_by: null,
  }
  const handlers = {
    'GET /alerts/events': () => page([event]),
    'GET /metrics/catalog': () => ({ body: { items: [cpu] } }),
  }
  mockApi(handlers)
  const viewer = await mountWithApp(AlertTable, { props: { status: 'firing' } }, 'viewer')
  expect(viewer.wrapper.text()).toContain('95.0%')
  expect(viewer.wrapper.text()).not.toContain('Acknowledge')
  viewer.wrapper.unmount()

  const calls = mockApi({ ...handlers, 'POST /alerts/events/e1/acknowledge': () => ({ body: event }) })
  const admin = await mountWithApp(AlertTable, { props: { status: 'firing' } })
  await admin.wrapper
    .findAll('button')
    .find((b) => b.text() === 'Acknowledge')
    ?.trigger('click')
  await flushPromises()
  expect(calls.some((c) => c.path === '/alerts/events/e1/acknowledge')).toBe(true)
})

it('explains a failed sign-in and clears the password', async () => {
  mockApi({ 'POST /auth/login': () => apiError(401, 'invalid_credentials', 'Email or password is incorrect.') })
  const { wrapper } = await mountWithApp(LoginPage)
  await wrapper.find('#email').setValue('a@example.com')
  await wrapper.find('#password').setValue('nope')
  await wrapper.find('form').trigger('submit')
  await flushPromises()
  expect(wrapper.text()).toContain('Email or password is incorrect.')
  expect(wrapper.find<HTMLInputElement>('#password').element.value).toBe('')
})
