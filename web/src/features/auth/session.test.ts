// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createSession, type Session } from './session'
const response = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
const protectedStatus = { mode: 'protected', authenticated: true, subject: 'synthetic-admin' }
describe('framework session lifecycle', () => {
  let session: Session | undefined
  beforeEach(() => { sessionStorage.clear(); localStorage.clear() })
  afterEach(() => { session?.dispose(); vi.restoreAllMocks() })
  it('opens an unauthenticated server without presenting a login gate or storing credentials', async () => {
    sessionStorage.setItem('csp.admin.token', 'obsolete-synthetic')
    session = createSession(vi.fn<typeof fetch>().mockResolvedValue(response({ mode: 'open', authenticated: true, subject: 'admin' })))
    await session.probe()
    expect(session.state.value).toBe('ready')
    expect(session.status.value?.mode).toBe('open')
    expect(sessionStorage.getItem('csp.admin.token')).toBeNull()
  })
  it('handles protected status, invalid login, successful login and immediate private-state cleanup on logout', async () => {
    let resolveLogout!: (result: Response) => void
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(response({ ...protectedStatus, authenticated: false }))
      .mockResolvedValueOnce(response({}, 401))
      .mockResolvedValueOnce(response({ ...protectedStatus, csrf_token: 'synthetic-csrf' }))
      .mockImplementationOnce(() => new Promise(resolve => { resolveLogout = resolve }))
    session = createSession(fetcher)
    await session.probe()
    expect(session.state.value).toBe('signedOut')
    expect(await session.login('bad-synthetic')).toBe(false)
    expect(session.failure.value).toBe('invalid')
    expect(await session.login('synthetic-admin-token')).toBe(true)
    const cleanup = vi.fn()
    session.registerCleanup(cleanup)
    const logout = session.logout()
    expect(session.canRead.value).toBe(false)
    expect(sessionStorage.getItem('csp.admin.token')).toBeNull()
    expect(cleanup).toHaveBeenCalledOnce()
    const headers = new Headers(fetcher.mock.calls[3]![1]?.headers)
    expect(headers.get('Authorization')).toBe('Bearer synthetic-admin-token')
    expect(headers.get('X-CSRF-Token')).toBe('synthetic-csrf')
    resolveLogout(response({ message: 'Logged out successfully' }))
    await logout
    expect(session.pending.value).toBe(false)
    expect(session.failure.value).toBeNull()
  })
  it('rejects stale probe results after a newer login and aborts the earlier request', async () => {
    let resolve!: (result: Response) => void
    const fetcher = vi.fn<typeof fetch>().mockImplementationOnce(() => new Promise(done => { resolve = done })).mockResolvedValueOnce(response(protectedStatus))
    session = createSession(fetcher)
    const probe = session.probe()
    expect(await session.login('synthetic-new')).toBe(true)
    expect(fetcher.mock.calls[0]![1]?.signal?.aborted).toBe(true)
    resolve(response({ ...protectedStatus, authenticated: false }))
    await probe
    expect(session.state.value).toBe('ready')
  })
  it('keeps working in memory with denied storage', async () => {
    vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => { throw new Error('denied') })
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockResolvedValueOnce(response({ total: 1 }))
    session = createSession(fetcher)
    expect(await session.login('synthetic-memory-token')).toBe(true)
    await session.api.get('/api/v1/nodes')
    expect(new Headers(fetcher.mock.calls[1]![1]?.headers).get('Authorization')).toBe('Bearer synthetic-memory-token')
  })
  it('clears caches on a private 401 and cannot be invalidated by an older 401', async () => {
    let resolve!: (result: Response) => void
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus))
      .mockImplementationOnce(() => new Promise(done => { resolve = done }))
      .mockResolvedValueOnce(response(protectedStatus)).mockResolvedValueOnce(response({}, 401))
    session = createSession(fetcher)
    await session.login('synthetic-first')
    const stale = session.api.get('/api/v1/nodes')
    await session.login('synthetic-second')
    resolve(response({}, 401))
    await expect(stale).rejects.toMatchObject({ name: 'StaleSessionError' })
    expect(session.canRead.value).toBe(true)
    const cleanup = vi.fn()
    session.registerCleanup(cleanup)
    await expect(session.api.get('/api/v1/nodes')).rejects.toMatchObject({ status: 401 })
    expect(session.state.value).toBe('signedOut')
    expect(cleanup).toHaveBeenCalledOnce()
  })
  it('reports unconfirmed server logout and does not silently restore its cookie session on the next probe', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockRejectedValueOnce(new TypeError('offline')).mockResolvedValueOnce(response(protectedStatus))
    session = createSession(fetcher)
    await session.login('synthetic')
    await session.logout()
    expect(session.failure.value).toBe('logoutUnconfirmed')
    await session.probe()
    expect(session.state.value).toBe('signedOut')
  })
  it('rotates security atomically, reads canonical settings, and fences an old 401', async () => {
    let resolveOld!: (result: Response) => void
    const settings = { admin_auth_enabled: true, export_auth_enabled: false, token_configured: true, admin_mode: 'protected', export_mode: 'open' }
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response({ ...protectedStatus, csrf_token: 'old-csrf' }))
      .mockImplementationOnce(() => new Promise(done => { resolveOld = done }))
      .mockResolvedValueOnce(response(settings)).mockResolvedValueOnce(response(settings)).mockResolvedValueOnce(response(protectedStatus))
    session = createSession(fetcher); await session.login('synthetic-old')
    const old = session.api.get('/api/v1/nodes').catch(error => error)
    const cleanup = vi.fn(); session.registerCleanup(cleanup)
    const result = await session.updateSecurity({ admin_auth_enabled: true, export_auth_enabled: false, token: 'synthetic-new' })
    expect(result).toEqual({ outcome: 'confirmed', settings })
    expect(fetcher.mock.calls[2]![1]?.method).toBe('PUT')
    expect(new Headers(fetcher.mock.calls[2]![1]?.headers).get('Authorization')).toBe('Bearer synthetic-old')
    expect(new Headers(fetcher.mock.calls[3]![1]?.headers).get('Authorization')).toBe('Bearer synthetic-new')
    expect(new Headers(fetcher.mock.calls[3]![1]?.headers).get('X-CSRF-Token')).toBeNull()
    expect(session.knownToken.value).toBe('synthetic-new'); expect(cleanup).toHaveBeenCalledOnce()
    resolveOld(response({}, 401)); expect(await old).toMatchObject({ name: 'StaleSessionError' })
    expect(session.canRead.value).toBe(true)
  })
  it('does not repeat a security write when canonical verification is unavailable', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockResolvedValueOnce(response({})).mockRejectedValueOnce(new Error('offline'))
    session = createSession(fetcher); await session.login('synthetic-old')
    expect(await session.updateSecurity({ admin_auth_enabled: true, export_auth_enabled: true, token: 'synthetic-new' })).toEqual({ outcome: 'unconfirmed' })
    expect(session.state.value).toBe('signedOut'); expect(session.knownToken.value).toBeNull(); expect(session.failure.value).toBe('securityUnconfirmed')
    expect(session.pending.value).toBe(false)
    expect(await session.updateSecurity({ admin_auth_enabled: true, export_auth_enabled: true, token: 'synthetic-new' })).toEqual({ outcome: 'rejected' })
    expect(fetcher.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
  })
  it.each([
    ['malformed 200', () => Promise.resolve(new Response('{truncated'))],
    ['aborted write', () => Promise.reject(new DOMException('Aborted', 'AbortError'))],
    ['timeout response', () => Promise.resolve(response({}, 408))],
    ['client-disconnected response', () => Promise.resolve(response({}, 499))],
    ['malformed 201', () => Promise.resolve(new Response('{truncated', { status: 201 }))],
  ] as const)('uses unknown-outcome security handling for %s without replay', async (_label, failedWrite) => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockImplementationOnce(failedWrite)
    session = createSession(fetcher); await session.login('synthetic-old')
    expect(await session.updateSecurity({ admin_auth_enabled: true, export_auth_enabled: true, token: 'synthetic-new' })).toEqual({ outcome: 'unconfirmed' })
    expect(session.knownToken.value).toBeNull(); expect(session.failure.value).toBe('securityUnconfirmed'); expect(session.state.value).toBe('signedOut')
    expect(fetcher.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
  })
  it('preserves the current session and private drafts on an explicit rejected security change', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockResolvedValueOnce(response({}, 422))
    session = createSession(fetcher); await session.login('synthetic-old')
    const cleanup = vi.fn(); session.registerCleanup(cleanup)
    expect(await session.updateSecurity({ admin_auth_enabled: true, export_auth_enabled: true })).toEqual({ outcome: 'rejected' })
    expect(session.canRead.value).toBe(true); expect(session.knownToken.value).toBe('synthetic-old'); expect(cleanup).not.toHaveBeenCalled()
  })
  it('supports cookie session recovery without fabricating a bearer', async () => {
    sessionStorage.setItem('csp.admin.csrf', 'synthetic-cookie-csrf')
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response(protectedStatus)).mockResolvedValueOnce(response({}))
    session = createSession(fetcher)
    await session.probe()
    expect(session.canRead.value).toBe(true)
    await session.api.post('/api/v1/settings/example', {})
    const headers = new Headers(fetcher.mock.calls[1]![1]?.headers)
    expect(headers.get('Authorization')).toBeNull()
    expect(headers.get('X-CSRF-Token')).toBe('synthetic-cookie-csrf')
  })
})
