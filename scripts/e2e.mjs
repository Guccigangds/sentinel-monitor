// End-to-end test of the complete product with real components: Docker Compose,
// a browser, the agent running on this machine, a CPU spike and a webhook
// receiver. Only the receiver stands in for Discord.
//
//   node scripts/e2e.mjs            run and clean up
//   KEEP=1 node scripts/e2e.mjs     leave the stack running
//   E2E_BROWSER=chrome|msedge       choose the installed browser
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import { mkdirSync } from 'node:fs'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { availableParallelism, constants, setPriority, tmpdir } from 'node:os'
import path from 'node:path'
import { Client, compose, ROOT, setupToken, sleep, until } from './lib.mjs'

const { chromium } = createRequire(path.join(ROOT, 'frontend', 'package.json'))('playwright-core')
const PORT = Number(process.env.E2E_PORT ?? 18090)
const HOOK_PORT = 19099
const URL = `http://localhost:${PORT}`
const EMAIL = 'admin@example.com'
const PASSWORD = 'e2e only password'
const shots = path.join(ROOT, 'docs', 'screenshots')
const dc = compose('sentinel-e2e', { SENTINEL_PORT: String(PORT), SENTINEL_SUBNET: '172.31.251.0/24', E2E_WEBHOOK_PORT: String(HOOK_PORT), POSTGRES_PASSWORD: '', SENTINEL_ENCRYPTION_KEY: '' })

const started = Date.now()
const step = (text) => console.log(`[${((Date.now() - started) / 1000).toFixed(0).padStart(3)}s] ${text}`)
const cleanup = []
const messages = []
const titles = (prefix) => messages.filter((m) => m.startsWith(prefix)).length

const hook = createServer((req, res) => {
  let body = ''
  req.on('data', (d) => (body += d))
  req.on('end', () => {
    messages.push(JSON.parse(body).embeds[0].title)
    res.writeHead(204).end()
  })
}).listen(HOOK_PORT)
cleanup.push(() => hook.close())

const exe = path.join(tmpdir(), `sentinel-agent-e2e${process.platform === 'win32' ? '.exe' : ''}`)
let agent
let agentLog = ''
function startAgent(token) {
  agent = spawn(exe, { env: { ...process.env, AGENT_SERVER_URL: URL, AGENT_TOKEN: token, AGENT_COLLECTION_INTERVAL: '2s', AGENT_HOSTNAME: 'workstation.local', AGENT_LOG_LEVEL: 'debug' } })
  for (const s of [agent.stdout, agent.stderr]) s.on('data', (d) => (agentLog += d))
}
cleanup.push(() => agent?.kill())

/** Loads every core at low priority, so the machine stays usable. */
function burnCpu() {
  const procs = Array.from({ length: availableParallelism() }, () => {
    const p = spawn(process.execPath, ['-e', 'const e=Date.now()+45000;while(Date.now()<e);'])
    try {
      setPriority(p.pid, constants.priority.PRIORITY_LOW)
    } catch {} // eslint-disable-line no-empty
    return p
  })
  const stop = () => procs.forEach((p) => p.kill())
  cleanup.push(stop)
  return stop
}

async function main() {
  mkdirSync(shots, { recursive: true })
  step('build the agent and start the stack')
  const build = spawnSync('go', ['build', '-ldflags', '-X main.version=0.1.0', '-o', exe, './cmd/agent'], { cwd: path.join(ROOT, 'agent'), encoding: 'utf8' })
  assert.equal(build.status, 0, build.stderr)
  dc.run('down', '-v', '--remove-orphans')
  cleanup.push(() => process.env.KEEP || dc.run('down', '-v', '--remove-orphans'))
  dc.run('up', '-d', '--build', '--wait')
  assert.equal((await fetch(`${URL}/health/ready`)).status, 200)
  assert.equal(dc.run('port', 'frontend', '8080').trim(), `127.0.0.1:${PORT}`)

  const browser = await chromium.launch({ channel: process.env.E2E_BROWSER ?? (process.platform === 'win32' ? 'msedge' : 'chrome') })
  cleanup.push(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } })
  const problems = []
  page.on('pageerror', (e) => problems.push(e.message))
  page.on('console', (m) => m.type() === 'error' && !/401/.test(m.text()) && problems.push(m.text()))

  step('create the administrator in the browser')
  await page.goto(URL)
  await page.waitForURL('**/setup')
  await page.getByLabel('Setup token').fill(setupToken(dc.run('logs', '--no-log-prefix', 'backend')))
  await page.getByLabel('Name').fill('E2E Admin')
  await page.getByLabel('Email').fill(EMAIL)
  await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
  await page.getByLabel('Repeat password').fill(PASSWORD)
  await page.getByRole('button', { name: 'Create administrator' }).click()
  await page.waitForURL('**/dashboard')
  await page.getByTestId('refresh').getByText('Live').waitFor()
  const cookie = (await page.context().cookies()).find((c) => c.name.includes('sentinel'))
  assert.ok(cookie.httpOnly && cookie.sameSite === 'Strict', 'session cookie must be HttpOnly and SameSite=Strict')

  step('add a host and receive its token once')
  await page.getByRole('link', { name: 'Hosts', exact: true }).click()
  await page.getByRole('button', { name: 'Add host' }).click()
  await page.getByLabel('Name').fill('workstation')
  await page.getByRole('button', { name: 'Create token' }).click()
  const token = (await page.getByTestId('agent-token').textContent()).trim()
  assert.match(token, /^snt_[0-9a-f]{64}$/)
  await page.getByRole('button', { name: 'I have stored the token' }).click()

  step('configure notifications')
  await page.getByRole('link', { name: 'Settings', exact: true }).click()
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await page.getByRole('button', { name: 'Add channel' }).click()
  await page.getByLabel('Name').fill('ops')
  await page.getByLabel('Webhook URL').fill(`http://host.docker.internal:${HOOK_PORT}/api/webhooks/1/E2ESECRET`)
  await page.getByRole('button', { name: 'Save channel' }).click()
  await page.getByRole('button', { name: 'Send test' }).click()
  await until('the test message', () => titles('Test notification') === 1)

  step('start the agent on this machine')
  startAgent(token)
  await page.getByRole('link', { name: 'Hosts', exact: true }).click()
  // No reload: the change must arrive through the event stream.
  await page.getByRole('row', { name: /workstation/ }).getByText('Online').waitFor({ timeout: 20_000 })

  const api = new Client(URL)
  await api.login(EMAIL, PASSWORD)
  const host = (await api.call('GET', '/hosts')).items[0]
  const names = await until('all metric kinds', async () => {
    const found = new Set((await api.call('GET', `/metrics/hosts/${host.id}`)).items.map((m) => m.metric))
    return ['cpu.utilization', 'memory.utilization', 'filesystem.usage', 'network.io', 'network.throughput'].every((n) => found.has(`system.${n}`)) && found
  })
  assert.equal(Number(dc.sql(`SELECT count(DISTINCT metric_name) FROM metric_series`)), names.size)
  assert.ok(!/"rejected":[1-9]/.test(agentLog), 'the backend rejected metrics')

  step('create an alert rule in the browser')
  await page.getByRole('link', { name: 'Alerts', exact: true }).click()
  await page.getByRole('link', { name: 'Alert rules' }).click()
  await page.getByRole('button', { name: 'New rule' }).click()
  await page.getByRole('button', { name: 'Create rule' }).click()
  await page.getByText('Enter a name.').waitFor()
  await page.getByLabel('Name').fill('High CPU')
  const fillNumber = async (label, value) => {
    await page.getByLabel(label).fill(value)
    await page.getByLabel(label).press('Tab')
  }
  await fillNumber('Threshold (%)', '90')
  await fillNumber('For (minutes)', '0.1')
  await page.getByRole('button', { name: 'Create rule' }).click()
  await page.getByRole('cell', { name: 'High CPU', exact: true }).waitFor()

  step('cause a real CPU spike and wait for the alert')
  await page.getByRole('link', { name: /active alerts/ }).click()
  const stopBurning = burnCpu()
  await until('the firing notification', () => titles('Alert firing: High CPU') === 1, 40)
  await page.getByRole('table', { name: 'Alerts' }).first().getByText('High CPU').waitFor()
  await page.getByRole('button', { name: 'Acknowledge' }).click()
  await page.getByText('Acknowledged by E2E Admin').waitFor()
  await page.screenshot({ path: path.join(shots, 'alerts.png') })
  await sleep(5000) // two more evaluations must not notify again
  assert.equal(titles('Alert firing'), 1)

  step('stop the load and wait for the alert to resolve')
  stopBurning()
  await until('the resolved notification', () => titles('Alert resolved: High CPU') === 1, 40)
  assert.equal(dc.sql(`SELECT string_agg(status || ':' || resolution_reason, ',') FROM alert_events`), 'resolved:recovered')

  step('stop the agent: the host goes offline, then recovers')
  agent.kill()
  await until('the offline notification', () => titles('Host offline: workstation') === 1, 30)
  assert.equal((await api.call('GET', `/hosts/${host.id}/status`)).status, 'offline')
  startAgent(token)
  await until('the online notification', () => titles('Host online: workstation') === 1, 20)

  step('take the backend down for a while: the agent buffers and nothing is lost')
  const before = dc.sql(`SELECT max(timestamp) FROM metric_points`)
  dc.run('stop', 'backend')
  await sleep(7000)
  dc.run('start', 'backend')
  await until('readiness', async () => (await fetch(`${URL}/health/ready`)).ok, 40)
  await until('delivery after the outage', () => /connection restored/.test(agentLog), 60)
  await sleep(3000)
  const [gap, count] = dc
    .sql(`SELECT extract(epoch FROM max(d)), count(*) FROM (SELECT p.timestamp - lag(p.timestamp) OVER (ORDER BY p.timestamp) AS d
    FROM metric_points p JOIN metric_series s ON s.id = p.series_id WHERE s.metric_name = 'system.memory.utilization'
    AND p.timestamp >= '${before}') x`)
    .split('|')
    .map(Number)
  assert.ok(count >= 5, `too few samples around the outage: ${count}`)
  assert.ok(gap < 4, `samples are missing after the outage: ${gap}s gap`)
  await page.getByTestId('refresh').getByText('Live').waitFor({ timeout: 30_000 }) // reconnected by itself

  step('look at every page')
  problems.length = 0 // the outage legitimately failed some requests
  const visit = async (url, ready, file, options = {}) => {
    await page.goto(URL + url)
    await ready()
    const range = page.getByRole('combobox', { name: 'Time range' })
    if (await range.count()) {
      await range.click()
      await page.getByRole('option', { name: 'Last 15 minutes' }).click()
    }
    await sleep(700)
    if (file) await page.screenshot({ path: path.join(shots, file), ...options })
  }
  const charts = (n) => () => until(`${n} charts`, async () => (await page.locator('canvas').count()) >= n)
  await visit('/dashboard', charts(4), 'dashboard.png')
  await visit(`/hosts/${host.id}`, charts(3), 'host.png')
  await visit('/hosts', () => page.getByRole('link', { name: 'workstation', exact: true }).waitFor(), 'hosts.png')
  await visit('/metrics', charts(1), 'metrics.png')
  await visit('/alerts/rules', () => page.getByRole('cell', { name: 'High CPU', exact: true }).waitFor(), 'rules.png')
  await visit('/settings', () => page.getByText('Email').waitFor())
  await page.getByRole('tab', { name: 'Users and audit' }).click()
  await page.getByText('agent.enrolled').waitFor()
  await page.getByRole('button', { name: 'Switch to light theme' }).click()
  await visit('/dashboard', charts(4), 'dashboard-light.png')
  await page.setViewportSize({ width: 390, height: 844 })
  await visit('/dashboard', charts(4), 'mobile.png')
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  assert.ok(overflow <= 0, `the page scrolls sideways by ${overflow}px on a phone`)
  assert.deepEqual(problems, [], 'browser console errors')

  step('no secret in any log, session ends on sign-out')
  const logs = dc.run('logs') + agentLog
  for (const secret of [token, PASSWORD, 'E2ESECRET', cookie.value]) assert.ok(!logs.includes(secret), 'a secret was logged')
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.getByRole('button', { name: 'User menu' }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await page.waitForURL('**/login')
  assert.equal((await fetch(`${URL}/api/v1/auth/me`, { headers: { Cookie: `${cookie.name}=${cookie.value}` } })).status, 401)
  step(`PASSED; ${messages.length} notifications: ${messages.join(' | ')}`)
}

let failed = false
try {
  await main()
} catch (e) {
  failed = true
  console.error('FAILED:', e)
  console.error('--- agent log (tail)\n' + agentLog.slice(-1500))
  try {
    console.error('--- backend log (tail)\n' + dc.run('logs', '--tail', '25', 'backend'))
  } catch {} // eslint-disable-line no-empty
}
for (const f of cleanup.reverse()) {
  try {
    await f()
  } catch (e) {
    console.error('cleanup:', e.message)
  }
}
process.exit(failed ? 1 : 0)
