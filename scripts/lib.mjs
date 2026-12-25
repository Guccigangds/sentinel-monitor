// Shared helpers for the end-to-end test and the benchmark.
import { execFileSync, spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

export const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

export function compose(project, env) {
  const dir = path.join(ROOT, 'deployments', 'docker')
  const base = ['compose', '-p', project, '-f', path.join(dir, 'docker-compose.yml'), '-f', path.join(dir, 'docker-compose.e2e.yml')]
  const options = { env: { ...process.env, ...env }, maxBuffer: 64 << 20, encoding: 'utf8' }
  return {
    run(...args) {
      const r = spawnSync('docker', [...base, ...args], options)
      if (r.status !== 0) throw new Error(`docker compose ${args.join(' ')} failed:\n${r.stderr}`)
      return r.stdout
    },
    sql: (query) =>
      execFileSync('docker', [...base, 'exec', '-T', 'postgres', 'psql', '-U', 'sentinel', '-d', 'sentinel', '-X', '-A', '-t', '-c', query], options).trim(),
  }
}

export async function until(what, fn, seconds = 30, every = 500) {
  const end = Date.now() + seconds * 1000
  let last
  for (;;) {
    try {
      const v = await fn()
      if (v) return v
    } catch (e) {
      last = e
    }
    if (Date.now() > end) throw new Error(`timed out after ${seconds}s waiting for ${what}${last ? `: ${last.message}` : ''}`)
    await sleep(every)
  }
}

/** Minimal API client with cookie and CSRF handling. */
export class Client {
  constructor(base) {
    this.base = `${base}/api/v1`
    this.headers = {}
  }
  async call(method, url, body) {
    const res = await fetch(this.base + url, {
      method,
      headers: { ...this.headers, ...(body && { 'Content-Type': 'application/json' }) },
      body: body && JSON.stringify(body),
    })
    const cookie = res.headers.get('set-cookie')
    if (cookie) this.headers.Cookie = cookie.split(';')[0]
    const text = await res.text()
    const data = text ? JSON.parse(text) : null
    if (!res.ok) throw new Error(`${method} ${url}: HTTP ${res.status} ${text}`)
    return data
  }
  async login(email, password) {
    this.headers['X-CSRF-Token'] = (await this.call('POST', '/auth/login', { email, password })).csrf_token
  }
}

export function setupToken(logs) {
  const m = /setup token:\s+[^\n]*\n[^\n]*?([0-9a-f]{32})/.exec(logs) ?? /\b([0-9a-f]{32})\b/.exec(logs)
  if (!m) throw new Error('no setup token in the backend log')
  return m[1]
}
