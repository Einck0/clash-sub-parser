// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, createApi, StaleSessionError } from './transport'

const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'synthetic-request' } })
describe('new administration transport', () => {
  let epoch = 1
  let bearer: string | null = 'synthetic-token'
  let csrf: string | null = 'synthetic-csrf'
  const unauthorized = vi.fn()
  beforeEach(() => { epoch = 1; bearer = 'synthetic-token'; csrf = 'synthetic-csrf'; unauthorized.mockClear() })
  afterEach(() => vi.restoreAllMocks())
  const client = (fetcher: typeof fetch) => createApi({ fetcher, credentials: () => ({ epoch, bearer, csrf }), onUnauthorized: unauthorized })

  it('uses same-origin cookies, bearer, CSRF, typed body and cancellation; unwraps envelopes', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ data: { revision: 2 } }))
    const api = client(fetcher)
    const controller = new AbortController()
    await expect(api.patch('/api/v1/settings/dns', { enabled: true }, { signal: controller.signal, headers: { 'If-Match': 'revision-1' }, params: { validate: true, ignored: undefined } })).resolves.toEqual({ revision: 2 })
    const [url, init] = fetcher.mock.calls[0]!
    expect(url).toBe('/api/v1/settings/dns?validate=true')
    expect(init).toMatchObject({ credentials: 'same-origin', redirect: 'error', signal: controller.signal, body: '{"enabled":true}' })
    const headers = new Headers(init?.headers)
    expect(headers.get('Authorization')).toBe('Bearer synthetic-token')
    expect(headers.get('X-CSRF-Token')).toBe('synthetic-csrf')
    expect(headers.get('If-Match')).toBe('revision-1')
    expect(headers.get('X-Request-ID')).toBeTruthy()
  })
  it.each(['https://outside.invalid/api/v1/nodes', '//outside.invalid/api/v1/nodes', '/api/v1/../../../private', '/api/v1/\\outside.invalid', '/api/v1/nodes#secret'])('rejects paths outside the transport boundary: %s', async path => {
    const fetcher = vi.fn<typeof fetch>()
    await expect(client(fetcher).get(path)).rejects.toThrow()
    expect(fetcher).not.toHaveBeenCalled()
  })
  it('supports cookie-only CSRF and never sends CSRF on a read', async () => {
    bearer = null
    const responses: Response[] = []
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => {
      // A real fetch returns a fresh, single-use body for each request.
      const response = json({ data: {} })
      responses.push(response)
      return response
    })
    const api = client(fetcher)
    await api.post('/api/v1/auth/logout')
    expect(new Headers(fetcher.mock.calls[0]![1]?.headers).get('Authorization')).toBeNull()
    expect(new Headers(fetcher.mock.calls[0]![1]?.headers).get('X-CSRF-Token')).toBe('synthetic-csrf')
    await api.get('/api/v1/nodes')
    expect(new Headers(fetcher.mock.calls[1]![1]?.headers).get('X-CSRF-Token')).toBeNull()
    expect(responses).toHaveLength(2)
    expect(responses[0]).not.toBe(responses[1])
    expect(responses.every(response => response.bodyUsed)).toBe(true)
  })
  it('sends revision-bearing DELETE bodies without losing CSRF or cancellation', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ data: {} }))
    const signal = new AbortController().signal
    await client(fetcher).delete('/api/v1/proxy-chains/synthetic', { body: { config_version: 3, expected_revision: 'r2' }, signal })
    expect(fetcher.mock.calls[0]![1]).toMatchObject({ method: 'DELETE', body: '{"config_version":3,"expected_revision":"r2"}', signal })
    expect(new Headers(fetcher.mock.calls[0]![1]?.headers).get('X-CSRF-Token')).toBe('synthetic-csrf')
  })
  it('exposes only bounded diagnostic codes and never prose, node identifiers, or secret fields', async () => {
    const payload = { code: 'publication_preflight_rejected', diagnostics: [{ code: 'filtered_nodes_empty', message: 'secret-url', node_id: 'secret-node', target: 'secret-target', severity: 'warning', excluded_count: 2 }], token: 'secret-token' }
    const error = await client(vi.fn<typeof fetch>().mockResolvedValue(json(payload, 409))).post('/api/v1/publications/preview', {}).catch(error => error)
    expect(error).toBeInstanceOf(ApiError)
    if (!(error instanceof ApiError)) throw error
    expect(error.details).toEqual({ diagnostics: [{ code: 'filtered_nodes_empty', severity: 'warning', excluded_count: 2 }] })
    expect(JSON.stringify(error)).not.toContain('secret')
  })
  it('retains status/code/request ID but does not expose raw secret-bearing error bodies', async () => {
    const api = client(vi.fn<typeof fetch>().mockResolvedValue(json({ error: { code: 'revision_conflict', message: 'secret-subscription-url', details: { token: 'secret' } } }, 409)))
    const error: unknown = await api.put('/api/v1/settings/dns', {}).catch(error => error)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 409, code: 'revision_conflict', requestId: 'synthetic-request', details: undefined })
    expect(String(error)).not.toContain('secret')
  })
  it.each([200, 401])('rejects late responses from an earlier session (%s) without invalidating a new login', async status => {
    let resolve!: (response: Response) => void
    const api = client(vi.fn<typeof fetch>().mockImplementation(() => new Promise(done => { resolve = done })))
    const request = api.get('/api/v1/nodes')
    epoch++
    bearer = 'new-synthetic-token'
    resolve(json({ data: { total: 4 } }, status))
    await expect(request).rejects.toBeInstanceOf(StaleSessionError)
    expect(unauthorized).not.toHaveBeenCalled()
  })
  it('invalidates a current private 401, but lets login own its failed authentication', async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({}, 401))
    const api = client(fetcher)
    await expect(api.get('/api/v1/nodes')).rejects.toMatchObject({ status: 401 })
    expect(unauthorized).toHaveBeenCalledWith(1)
    unauthorized.mockClear()
    await expect(api.post('/api/v1/auth/login', { token: 'synthetic' })).rejects.toMatchObject({ status: 401 })
    expect(unauthorized).not.toHaveBeenCalled()
  })
  it('does not publish an aborted response even when a fetch implementation ignores the signal', async () => {
    let resolve!: (response: Response) => void
    const api = client(vi.fn<typeof fetch>().mockImplementation(() => new Promise(done => { resolve = done })))
    const controller = new AbortController()
    const request = api.get('/api/v1/nodes', { signal: controller.signal })
    controller.abort()
    resolve(json({ data: {} }))
    await expect(request).rejects.toMatchObject({ name: 'AbortError' })
  })
  it('supports explicit text responses and rejects malformed JSON instead of inventing a success object', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(new Response('synthetic: yaml')).mockResolvedValueOnce(new Response('<html>error</html>'))
    const api = client(fetcher)
    await expect(api.get('/api/v1/preview', { responseType: 'text' })).resolves.toBe('synthetic: yaml')
    await expect(api.get('/api/v1/nodes')).rejects.toMatchObject({ code: 'invalid_response' })
  })
})
