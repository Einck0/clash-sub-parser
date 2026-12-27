// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const response = (body: unknown, init: ResponseInit = {}) => new Response(JSON.stringify(body), {
  status: 200,
  headers: { 'content-type': 'application/json' },
  ...init,
})

async function freshSession(fetcher: typeof fetch) {
  vi.resetModules()
  vi.stubGlobal('fetch', fetcher)
  const client = await import('../../api/client')
  const auth = await import('./session')
  return { ...client, ...auth }
}

describe('auth session state machine', () => {
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('starts checking and records an open status without throwing', async () => {
    const fetcher = vi.fn(async () => response({ data: { mode: 'open', authenticated: true, subject: 'admin' } }))
    const { session, refreshSession } = await freshSession(fetcher)
    expect(session.phase).toBe('checking')
    await expect(refreshSession()).resolves.toBeUndefined()
    expect(session).toMatchObject({ mode: 'open', authenticated: true, phase: 'ready', expired: false })
  })

  it('locks a protected unauthenticated session', async () => {
    const fetcher = vi.fn(async () => response({ data: { mode: 'protected', authenticated: false, subject: '' } }))
    const { session, refreshSession } = await freshSession(fetcher)
    await refreshSession()
    expect(session).toMatchObject({ mode: 'protected', authenticated: false, phase: 'locked' })
  })

  it('invalidates an authenticated session on a normal 401', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true } }))
      .mockResolvedValueOnce(response({ error: { code: 'unauthorized' } }, { status: 401 }))
    const { session, login, api } = await freshSession(fetcher)
    await login('memory-token-fixture')
    await expect(api.get('/api/v1/nodes')).rejects.toMatchObject({ status: 401 })
    expect(session).toMatchObject({ authenticated: false, phase: 'locked', expired: true })
  })

  it('keeps failures in session state rather than rejecting refreshSession', async () => {
    const fetcher = vi.fn(async () => response({ error: { code: 'network_unavailable' } }, { status: 503 }))
    const { session, refreshSession } = await freshSession(fetcher)
    await expect(refreshSession()).resolves.toBeUndefined()
    expect(session.phase).toBe('failed')
    expect(session.authenticated).toBe(false)
  })

  it('records a rejected login as locked state instead of exposing the server message', async () => {
    const fetcher = vi.fn(async () => response({ error: { code: 'unauthorized', message: 'do not show this' } }, { status: 401 }))
    const { session, login } = await freshSession(fetcher)
    await expect(login('wrong-fixture-token')).resolves.toBeUndefined()
    expect(session).toMatchObject({ authenticated: false, phase: 'locked', failure: 'invalid' })
  })

  it('logs in with a cookie, confirms protected status, and uses CSRF on unsafe requests only', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true, csrf_token: 'csrf-fixture' } }, {
        headers: { 'set-cookie': 'csp_session=session-fixture' },
      }))
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true, subject: 'admin' } }))
      .mockResolvedValueOnce(response({ data: { ok: true } }))
    const { session, login, api } = await freshSession(fetcher)
    await expect(login('token-fixture')).resolves.toBeUndefined()
    expect(session).toMatchObject({ mode: 'protected', authenticated: true, phase: 'ready', expired: false })
    expect(fetcher.mock.calls[0][0]).toBe('/api/v1/auth/login')
    expect(JSON.parse(String(fetcher.mock.calls[0][1]?.body))).toEqual({ token: 'token-fixture' })
    expect(fetcher.mock.calls[1][0]).toBe('/api/v1/auth/status')
    expect(new Headers(fetcher.mock.calls[1][1]?.headers).has('X-CSRF-Token')).toBe(false)
    await api.post('/api/v1/settings', { enabled: false })
    expect(new Headers(fetcher.mock.calls[2][1]?.headers).get('X-CSRF-Token')).toBe('csrf-fixture')
    for (const key of Object.keys(sessionStorage)) {
      if (key.startsWith('csp')) expect(sessionStorage.getItem(key)).not.toContain('token-fixture')
    }
    for (const key of Object.keys(localStorage)) expect(localStorage.getItem(key)).not.toContain('token-fixture')
  })

  it('falls back to an in-memory bearer token when cookie login gives no CSRF token', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true } }))
      .mockResolvedValueOnce(response({ data: { ok: true } }))
    const { session, login, api } = await freshSession(fetcher)
    await login('memory-token-fixture')
    expect(fetcher).toHaveBeenCalledTimes(1)
    await api.post('/api/v1/settings', { enabled: true })
    const headers = new Headers(fetcher.mock.calls[1][1]?.headers)
    expect(headers.get('Authorization')).toBe('Bearer memory-token-fixture')
    expect(headers.has('X-CSRF-Token')).toBe(false)
    expect(localStorage.getItem('csp_token')).toBeNull()
    expect(session.authenticated).toBe(true)
  })

  it('does not require writable storage for a successful login', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('storage blocked') })
    const fetcher = vi.fn(async () => response({ data: { mode: 'protected', authenticated: true } }))
    const { session, login } = await freshSession(fetcher)
    await expect(login('memory-only-fixture')).resolves.toBeUndefined()
    expect(session.authenticated).toBe(true)
  })

  it('invalidates the session on csrf_validation_failed and clears it on logout', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true, csrf_token: 'csrf-fixture' } }))
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true } }))
      .mockResolvedValueOnce(response({ error: { code: 'csrf_validation_failed' } }, { status: 403 }))
      .mockResolvedValueOnce(response({ data: { ok: true } }))
    const { session, login, logout, api } = await freshSession(fetcher)
    await login('csrf-fixture-token')
    await expect(api.post('/api/v1/settings', {})).rejects.toMatchObject({ status: 403, code: 'csrf_validation_failed' })
    expect(session.authenticated).toBe(false)
    expect(session.expired).toBe(true)
    expect(session.phase).toBe('locked')
    await logout()
    expect(fetcher.mock.calls[3][0]).toBe('/api/v1/auth/logout')
    expect(session.authenticated).toBe(false)
    expect(session.expired).toBe(false)
  })

  it('does not let an older logout clear a new login', async () => {
    let finishLogout!: (response: Response) => void
    const fetcher = vi.fn()
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true, csrf_token: 'csrf-old' } }))
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true } }))
      .mockImplementationOnce(() => new Promise<Response>(resolve => { finishLogout = resolve }))
      .mockResolvedValueOnce(response({ data: { mode: 'protected', authenticated: true } }))
    const { session, login, logout } = await freshSession(fetcher)
    await login('first-fixture-token')
    const ending = logout()
    await login('next-fixture-token')
    finishLogout(response({ error: { code: 'unavailable' } }, { status: 503 }))
    await ending
    expect(session).toMatchObject({ authenticated: true, phase: 'ready' })
  })
})
