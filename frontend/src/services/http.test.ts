import { expect, it, vi } from 'vitest'
import { apiError, mockApi } from '@/test-utils'
import { ApiError, buildUrl, errorMessage, request, setCsrfToken, setUnauthorizedHandler } from './http'

it('drops empty query values and encodes the rest', () => {
  expect(buildUrl('/hosts', { search: 'a&b', status: '', page: 1, host: null })).toBe(
    '/api/v1/hosts?search=a%26b&page=1',
  )
})

it('sends the CSRF token only with changes', async () => {
  setCsrfToken('tok')
  const calls = mockApi({ 'GET /x': () => ({ body: {} }), 'POST /x': () => ({ status: 204 }) })
  await request('GET', '/x')
  expect(await request('POST', '/x', { body: { a: 1 } })).toBeUndefined()
  expect(calls[0]?.headers['X-CSRF-Token']).toBeUndefined()
  expect(calls[1]?.headers).toMatchObject({ 'X-CSRF-Token': 'tok', 'Content-Type': 'application/json' })
})

it('exposes structured errors', async () => {
  mockApi({ 'POST /x': () => apiError(422, 'validation_failed', 'Bad', { name: 'Too short' }) })
  await expect(request('POST', '/x')).rejects.toMatchObject({
    status: 422,
    code: 'validation_failed',
    fields: { name: 'Too short' },
  })
})

it('reports an ended session, but not a failed login', async () => {
  const ended = vi.fn()
  setUnauthorizedHandler(ended)
  mockApi({
    'GET /x': () => apiError(401, 'unauthorized', 'x'),
    'POST /login': () => apiError(401, 'invalid_credentials', 'x'),
  })
  await expect(request('POST', '/login')).rejects.toBeInstanceOf(ApiError)
  expect(ended).not.toHaveBeenCalled()
  await expect(request('GET', '/x')).rejects.toBeInstanceOf(ApiError)
  expect(ended).toHaveBeenCalledOnce()
})

it('handles an unreachable server and non-JSON answers', async () => {
  vi.stubGlobal('fetch', () => Promise.reject(new TypeError('failed')))
  await expect(request('GET', '/x')).rejects.toMatchObject({ code: 'network_error' })
  vi.stubGlobal('fetch', () => Promise.resolve(new Response('<html>', { status: 502 })))
  await expect(request('GET', '/x')).rejects.toMatchObject({ status: 502, code: 'unexpected_response' })
  expect(errorMessage(new TypeError('internal detail'))).not.toContain('internal detail')
})
