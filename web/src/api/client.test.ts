// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type ClientModule = typeof import('./client')

async function freshClient(fetcher: typeof fetch) {
  vi.resetModules()
  vi.stubGlobal('fetch', fetcher)
  return await import('./client') as ClientModule
}

const json = (body: unknown, init: ResponseInit = {}) => new Response(JSON.stringify(body), {
  status: 200,
  headers: { 'content-type': 'application/json' },
  ...init,
})

describe('API boundary', () => {
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('uses the singleton, deduplicates repeated query values, and preserves 0/false', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => json({ data: { ok: true } }))
    const { api } = await freshClient(fetcher)
    await api.get('/api/v1/nodes', {
      params: {
        protocol: ['ss', 'trojan', 'ss'],
        network_class: ['residential', 'datacenter', 'residential'],
        page: 0,
        include_summary: false,
        ignored: null,
        empty: [],
      },
    })
    const [url, init] = fetcher.mock.calls[0]
    const parsed = new URL(String(url), window.location.origin)
    expect(parsed.searchParams.getAll('protocol')).toEqual(['ss', 'trojan'])
    expect(parsed.searchParams.getAll('network_class')).toEqual(['residential', 'datacenter'])
    expect(parsed.searchParams.get('page')).toBe('0')
    expect(parsed.searchParams.get('include_summary')).toBe('false')
    expect(parsed.searchParams.has('ignored')).toBe(false)
    expect(parsed.searchParams.has('empty')).toBe(false)
    expect(new Headers(init?.headers).get('Accept')).toBe('application/json')
  })

  it('unwraps JSON data and handles an empty response', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(json({ data: { id: 'node-1' } }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
    const { api } = await freshClient(fetcher)
    await expect(api.get('/api/v1/nodes/node-1')).resolves.toEqual({ id: 'node-1' })
    await expect(api.delete('/api/v1/nodes/node-1')).resolves.toBeUndefined()
  })

  it('serializes JSON bodies, sends CSRF only for unsafe methods, and retains false fields', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => json({ data: null }))
    const { api, credentials } = await freshClient(fetcher)
    credentials('csrf-fixture')
    await api.get('/api/v1/auth/status')
    await api.post('/api/v1/auth/logout', { enabled: false, count: 0 })
    const getHeaders = new Headers(fetcher.mock.calls[0][1]?.headers)
    const postHeaders = new Headers(fetcher.mock.calls[1][1]?.headers)
    expect(getHeaders.has('X-CSRF-Token')).toBe(false)
    expect(postHeaders.get('X-CSRF-Token')).toBe('csrf-fixture')
    expect(postHeaders.get('Content-Type')).toContain('application/json')
    expect(JSON.parse(String(fetcher.mock.calls[1][1]?.body))).toEqual({ enabled: false, count: 0 })
  })

  it('rejects absolute cross-origin requests before calling fetch', async () => {
    const fetcher = vi.fn(async () => json({ data: true }))
    const { api } = await freshClient(fetcher)
    await expect(api.get('https://untrusted.invalid/api/v1/nodes')).rejects.toMatchObject({ code: 'invalid_path' })
    expect(fetcher).not.toHaveBeenCalled()
  })

  it('maps server errors to ApiError without exposing sensitive error text', async () => {
    const fetcher = vi.fn(async () => json({ error: {
      code: 'internal_error',
      message: 'database password=not-for-ui',
      details: { token: 'secret-fixture' },
    } }, { status: 500, headers: { 'content-type': 'application/json', 'X-Request-ID': 'req-fixture' } }))
    const { api, ApiError, errorText } = await freshClient(fetcher)
    let error: unknown
    try { await api.get('/api/v1/nodes') } catch (caught) { error = caught }
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 500, code: 'internal_error', requestId: 'req-fixture' })
    const text = errorText(error)
    expect(text).not.toContain('database password')
    expect(text).not.toContain('secret-fixture')
    expect(text.length).toBeGreaterThan(0)
  })

  it('does not let an old 401 invalidate a replacement session', async () => {
    let resolveOld!: (response: Response) => void
    const fetcher = vi.fn()
      .mockImplementationOnce(() => new Promise<Response>(resolve => { resolveOld = resolve }))
      .mockResolvedValueOnce(json({ data: { ok: true } }))
    const { api, credentials, onExpired } = await freshClient(fetcher)
    const expired = vi.fn()
    onExpired(expired)
    credentials('', 'old-fixture-token')
    const oldRequest = api.get('/api/v1/private')
    credentials('', 'new-fixture-token')
    await api.get('/api/v1/private')
    resolveOld(json({ error: { code: 'unauthorized' } }, { status: 401 }))
    await expect(oldRequest).rejects.toMatchObject({ status: 401 })
    expect(expired).not.toHaveBeenCalled()
  })
})
