// Performance measurement on a disposable stack:
//   1. sustained load: 10 agents every 5 s and 2 open dashboards
//   2. burst: the same agents without pauses, to find the ingestion ceiling
//   3. history: query times over 24 h of generated 5 s samples, with the real
//      execution plans captured by auto_explain
//
//   node scripts/bench.mjs --minutes 1        quick check
//   node scripts/bench.mjs --minutes 60       sustained load for an hour
import { execFileSync, spawn, spawnSync } from 'node:child_process'
import { mkdirSync, writeFileSync } from 'node:fs'
import { cpus, tmpdir, totalmem, version } from 'node:os'
import path from 'node:path'
import { Client, compose, ROOT, setupToken, sleep, until } from './lib.mjs'

const flag = (name, fallback) => {
  const i = process.argv.indexOf(`--${name}`)
  return i < 0 ? fallback : Number(process.argv[i + 1])
}
const MINUTES = flag('minutes', 1)
const PORT = flag('port', 18091)
const URL = `http://localhost:${PORT}`
const EMAIL = 'admin@example.com'
const PASSWORD = 'bench only password'
const dc = compose('sentinel-bench', { SENTINEL_PORT: String(PORT), SENTINEL_SUBNET: '172.31.252.0/24', E2E_AGENT_RATE: '100000', E2E_OFFLINE_AFTER: '45s', POSTGRES_PASSWORD: '', SENTINEL_ENCRYPTION_KEY: '' })
const say = (s) => console.log(`${new Date().toISOString().slice(11, 19)} ${s}`)
const exe = path.join(tmpdir(), `sentinel-loadgen${process.platform === 'win32' ? '.exe' : ''}`)

function loadgen(...args) {
  return new Promise((resolve, reject) => {
    const p = spawn(exe, ['-url', URL, ...args], { env: { ...process.env, LOADGEN_EMAIL: EMAIL, LOADGEN_PASSWORD: PASSWORD } })
    let out = ''
    let err = ''
    p.stdout.on('data', (d) => (out += d))
    p.stderr.on('data', (d) => (err += d))
    p.on('exit', (code) => (code === 0 ? resolve(JSON.parse(out)) : reject(new Error(err))))
  })
}

const MIB = { B: 1 / 2 ** 20, KiB: 1 / 1024, MiB: 1, GiB: 1024 }
function containerStats() {
  const names = ['backend', 'postgres', 'frontend'].map((s) => `sentinel-bench-${s}-1`)
  const out = execFileSync('docker', ['stats', '--no-stream', '--format', '{{.Name}}|{{.CPUPerc}}|{{.MemUsage}}', ...names], { encoding: 'utf8' })
  return Object.fromEntries(
    out.trim().split('\n').map((l) => {
      const [name, cpu, mem] = l.split('|')
      const [, n, unit] = /^([\d.]+)(\w+)/.exec(mem)
      return [name.split('-')[2], { cpu: parseFloat(cpu), mib: Number(n) * MIB[unit] }]
    }),
  )
}
async function watchStats(work) {
  const seen = []
  let done = false
  const loop = (async () => {
    while (!done) {
      seen.push(containerStats())
      for (let i = 0; i < 20 && !done; i++) await sleep(500)
    }
  })()
  try {
    const result = await work
    return { result, resources: summarize(seen) }
  } finally {
    done = true
    await loop
  }
}
function summarize(seen) {
  const r = {}
  for (const name of Object.keys(seen[0])) {
    const mem = seen.map((s) => s[name].mib)
    const cpu = seen.map((s) => s[name].cpu)
    r[name] = {
      memory_mib_first: Math.round(mem[0]),
      memory_mib_last: Math.round(mem.at(-1)),
      memory_mib_max: Math.round(Math.max(...mem)),
      cpu_percent_of_one_core_avg: +(cpu.reduce((a, b) => a + b, 0) / cpu.length).toFixed(1),
    }
  }
  return r
}

async function history(api) {
  say('generate 24 h of samples for the sustained hosts')
  // One statement per 100 series keeps transactions and WAL bursts moderate.
  dc.sql(`DELETE FROM hosts WHERE display_name LIKE 'burst-%'`)
  dc.sql(`ALTER SYSTEM SET max_wal_size = '4GB'`) // for the bulk load only
  dc.sql(`SELECT pg_reload_conf()`)
  const ids = dc.sql(`SELECT s.id FROM metric_series s ORDER BY s.id`).split('\n')
  for (let i = 0; i < ids.length; i += 100) {
    dc.sql(`SET session_replication_role = replica; INSERT INTO metric_points (series_id, timestamp, value)
      SELECT s, t, CASE WHEN m.metric_type = 'counter' THEN extract(epoch FROM t) * 1000 ELSE 50 + 40 * sin(extract(epoch FROM t) / 300 + s) END
      FROM unnest(ARRAY[${ids.slice(i, i + 100)}]::bigint[]) s JOIN metric_series m ON m.id = s,
           generate_series(date_trunc('minute', now()) - interval '24 hours', date_trunc('minute', now()) - interval '70 minutes', interval '5 seconds') t
      ORDER BY 1, 2 ON CONFLICT DO NOTHING`)
  }
  dc.sql('ALTER SYSTEM RESET max_wal_size')
  dc.sql('SELECT pg_reload_conf()')
  dc.sql('VACUUM (ANALYZE) metric_points')
  const size = dc.sql(`SELECT count(*), pg_total_relation_size('metric_points'), pg_indexes_size('metric_points') FROM metric_points`).split('|').map(Number)

  const host = (await api.call('GET', '/hosts?page_size=1')).items[0].id
  const hours = (h) => {
    const end = new Date()
    return `start=${new Date(end - h * 3600_000).toISOString()}&end=${end.toISOString()}`
  }
  const cases = {
    'one host CPU, 1 h': `/metrics/query?metric=system.cpu.utilization&host_id=${host}&group_by=host&${hours(1)}`,
    'one host CPU, 24 h': `/metrics/query?metric=system.cpu.utilization&host_id=${host}&group_by=host&${hours(24)}`,
    'fleet average CPU, 1 h': `/metrics/query?metric=system.cpu.utilization&group_by=none&${hours(1)}`,
    'fleet average CPU, 24 h': `/metrics/query?metric=system.cpu.utilization&group_by=none&${hours(24)}`,
    'every core of every host, 24 h': `/metrics/query?metric=system.cpu.utilization&group_by=series&${hours(24)}`,
    'network rate per interface, 24 h': `/metrics/query?metric=system.network.io&agg=rate&group_by=series&${hours(24)}`,
    'availability, 24 h': `/metrics/availability?${hours(24)}`,
    'overview tiles': '/metrics/summary',
    'host list': '/hosts?page_size=25&sort=cpu',
  }
  say('measure queries')
  const times = {}
  for (const [name, url] of Object.entries(cases)) {
    const ms = []
    for (let i = 0; i < 5; i++) {
      const t = performance.now()
      await api.call('GET', url)
      ms.push(performance.now() - t)
    }
    ms.sort((a, b) => a - b)
    times[name] = { median_ms: +ms[2].toFixed(1), max_ms: +ms[4].toFixed(1) }
  }

  say('capture execution plans')
  dc.sql(`ALTER SYSTEM SET session_preload_libraries = 'auto_explain'`)
  dc.sql(`ALTER SYSTEM SET auto_explain.log_min_duration = 0`)
  dc.sql(`ALTER SYSTEM SET auto_explain.log_analyze = on`)
  dc.sql(`ALTER SYSTEM SET auto_explain.log_buffers = on`)
  dc.sql(`SELECT pg_reload_conf()`)
  dc.run('restart', 'backend')
  await until('readiness', async () => (await fetch(`${URL}/health/ready`)).ok, 40)
  const since = new Date().toISOString()
  for (const name of ['one host CPU, 24 h', 'fleet average CPU, 24 h', 'availability, 24 h', 'overview tiles']) await api.call('GET', cases[name])
  await sleep(1000)
  const plans = dc.run('logs', '--no-log-prefix', '--since', since, 'postgres').split(/(?=^\d{4}-\d\d-\d\d .*LOG: {2}duration)/m)
  return { rows: size[0], table_and_index_bytes: size[1], index_bytes: size[2], times, plans: plans.filter((p) => /metric_points/.test(p)) }
}

let code = 0
try {
  const build = spawnSync('go', ['build', '-o', exe, './cmd/loadgen'], { cwd: path.join(ROOT, 'backend'), encoding: 'utf8' })
  if (build.status !== 0) throw new Error(build.stderr)
  say('start a fresh stack')
  dc.run('down', '-v', '--remove-orphans')
  dc.run('up', '-d', '--build', '--wait')
  const api = new Client(URL)
  await api.call('POST', '/setup', { setup_token: setupToken(dc.run('logs', '--no-log-prefix', 'backend')), display_name: 'Bench', email: EMAIL, password: PASSWORD })
  await api.login(EMAIL, PASSWORD)
  // Realistic work for the alert engine.
  for (const metric_name of ['system.cpu.utilization', 'system.memory.utilization', 'system.filesystem.utilization', 'sentinel.host.heartbeat_age'])
    await api.call('POST', '/alerts/rules', { name: metric_name, description: '', metric_name, condition_operator: 'gt', threshold: 85, evaluation_window_seconds: 60, severity: 'warning', enabled: true, host_id: null })

  say(`sustained load for ${MINUTES} min`)
  const sustained = await watchStats(loadgen('-duration', `${MINUTES}m`))
  // Ingest latency includes HTTP, authentication, validation and the insert.
  const db = dc.sql(`SELECT count(*), pg_total_relation_size('metric_points') FROM metric_points`).split('|').map(Number)
  say('burst for 20 s')
  const burst = await watchStats(loadgen('-duration', '20s', '-burst', '-viewers', '0', '-prefix', 'burst'))
  const { plans, ...hist } = await history(api)

  const report = {
    date: new Date().toISOString(),
    machine: { cpu: cpus()[0].model.trim(), logical_cores: cpus().length, memory_gib: Math.round(totalmem() / 2 ** 30), os: version(), docker: execFileSync('docker', ['info', '--format', '{{.ServerVersion}}, {{.NCPU}} CPUs, {{.MemTotal}} bytes, {{.OperatingSystem}}'], { encoding: 'utf8' }).trim() },
    sustained: { ...sustained, points_stored: db[0], bytes_on_disk: db[1] },
    burst,
    history: hist,
  }
  const dir = path.join(ROOT, 'scripts', 'results')
  mkdirSync(dir, { recursive: true })
  writeFileSync(path.join(dir, `bench-${MINUTES}m.json`), JSON.stringify(report, null, 2))
  writeFileSync(path.join(dir, `plans-${MINUTES}m.txt`), plans.join('\n'))
  console.log(JSON.stringify(report, null, 1))
} catch (e) {
  code = 1
  console.error('FAILED:', e)
}
try {
  if (!process.env.KEEP) dc.run('down', '-v', '--remove-orphans')
} catch (e) {
  console.error('cleanup:', e.message)
}
process.exit(code)
