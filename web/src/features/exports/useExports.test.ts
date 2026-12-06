// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { VueQueryPlugin } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { createQueryClient } from '../../shared/query/client'
import { useExports } from './useExports'
import { directURL, publicationPath, readPreview, targets } from './model'

const json = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
const preview = (target = 'mihomo') => ({ snapshot_id: 'synthetic-snapshot', target, snapshot_digest: 'snapshot-digest', content_digest: 'content-digest', content: 'synthetic: content', content_type: 'text/plain', filename: 'safe.yaml', manifest: { node_count: 2, excluded_count: 1, excluded: [{ node_id: 'excluded', display_name: 'Synthetic excluded', code: 'unsupported_protocol', reason: 'never render secret error' }] }, diagnostics: [{ code: 'unsupported_protocol', message: 'raw-secret' }] })
const publication = (state = 'active', token = 'synthetic-capability') => ({ publication: { id: 'synthetic-snapshot', target: 'mihomo', state, snapshot_digest: 'snapshot-digest', content_digest: 'content-digest', created_at: '2026-01-01T00:00:00Z' }, export_url: `/publish/v1/synthetic-snapshot?token=${token}` })
async function settle() { await new Promise(resolve => setTimeout(resolve, 0)); await nextTick() }

describe('new export consumer', () => {
  let desk: ReturnType<typeof useExports>
  let session: ReturnType<typeof createSession>
  let client: ReturnType<typeof createQueryClient>
  let app: ReturnType<typeof createApp>
  let fetcher: ReturnType<typeof vi.fn<typeof fetch>>
  let host: HTMLDivElement
  beforeEach(() => {
    sessionStorage.clear(); localStorage.clear()
    fetcher = vi.fn<typeof fetch>().mockImplementation(async (path, init) => {
      if (path === '/api/v1/auth/status') return json({ mode: 'open', authenticated: true, subject: 'admin' })
      if (path === '/api/v1/settings/auth') return json({ export_mode: 'open' })
      if (path === '/api/v1/settings/public-base-url') return json({ public_base_url: 'https://synthetic.invalid/csp' })
      if (path === '/api/v1/publications/preview') return json(preview(JSON.parse(String(init?.body)).target))
      if (path === '/api/v1/publications') return json(publication())
      if (path === '/api/v1/publications/synthetic-snapshot') return json(publication())
      if (path === '/api/v1/auth/logout') return json({ message: 'Logged out successfully' })
      throw new Error('Unexpected synthetic endpoint')
    })
    host = document.createElement('div'); document.body.append(host)
  })
  async function mount() {
    session = createSession(fetcher); await session.probe()
    client = createQueryClient(); client.setDefaultOptions({ queries: { retry: false } })
    app = createApp({ setup() { desk = useExports(); return () => h('div') } })
    app.provide(servicesKey, { api: session.api, session, queryClient: client }).use(VueQueryPlugin, { queryClient: client })
    app.mount(host); await settle(); await settle()
  }
  afterEach(() => { app?.unmount(); session?.dispose(); client?.clear(); host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals() })

  it.each(targets)('constructs $id live links from canonical saved base and independent mode', async target => {
    await mount(); desk.target.value = target.id; await nextTick()
    expect(desk.liveURL.value).toBe(`https://synthetic.invalid/csp${target.path}`)
    expect(directURL(target.id, 'https://saved.invalid/path/', 'protected', 'synthetic + secret', 'https://ignored.invalid')).toBe(`https://saved.invalid/path${target.path}?token=synthetic%20%2B%20secret`)
  })
  it('requires explicit secret in cookie-only protected mode and clears it on identity change', async () => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => path === '/api/v1/settings/auth' ? json({ export_mode: 'protected' }) : original(path, init))
    await mount(); expect(desk.liveURL.value).toBe('')
    desk.secret.value = 'synthetic-export'; expect(desk.liveURL.value).toContain('token=synthetic-export')
    await session.logout(); expect(desk.secret.value).toBe(''); expect(desk.manualCopy.value).toBe('')
  })
  it.each(['/api/v1/settings/auth', '/api/v1/settings/public-base-url'])('does not invent public/default delivery when %s fails', async failing => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => path === failing ? json({}, 503) : original(path, init))
    await mount(); expect(desk.liveURL.value).toBe(''); expect(desk.deliveryReady.value).toBe(false)
  })
  it('provides manual copy when clipboard rejects without persisting capability', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('Denied')) } })
    await mount(); await desk.copy(desk.liveURL.value)
    expect(desk.manualCopy.value).toBe(desk.liveURL.value); expect(desk.copied.value).toBe(false)
    expect(sessionStorage.length).toBe(0); expect(localStorage.length).toBe(0)
  })
  it('freezes the exact preview, blocks repeated writes after a failed readback, then confirms and revokes', async () => {
    let reads = 0; let revoked = false
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/synthetic-snapshot') { reads++; return reads === 1 ? json({}, 503) : json(publication(revoked ? 'revoked' : 'active')) }
      if (path === '/api/v1/publications/synthetic-snapshot/revoke') { revoked = true; return json({ id: 'synthetic-snapshot', state: 'revoked' }) }
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(JSON.parse(String(fetcher.mock.calls.find(([path]) => path === '/api/v1/publications')?.[1]?.body))).toEqual({ target: 'mihomo', snapshot_id: 'synthetic-snapshot' })
    expect(desk.mutation.value).toBe('unconfirmed'); expect(desk.frozenURL.value).toBe('')
    await desk.publish(); expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
    await desk.retryConfirmation(); expect(desk.frozenURL.value).toBe('https://synthetic.invalid/csp/publish/v1/synthetic-snapshot?token=synthetic-capability')
    await desk.revoke(); expect(desk.publication.value?.state).toBe('revoked'); expect(desk.frozenURL.value).toBe('')
    desk.newSnapshot(); expect(desk.preview.value).toBeUndefined(); expect(desk.canPublish.value).toBe(false)
  })
  it('downloads frozen content without administrator credentials and releases its object URL', async () => {
    const createObjectURL = vi.fn(() => 'blob:synthetic-config')
    const revokeObjectURL = vi.fn()
    vi.stubGlobal('URL', class extends URL { static createObjectURL = createObjectURL; static revokeObjectURL = revokeObjectURL })
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const publicFetch = vi.fn<typeof fetch>().mockResolvedValue(new Response('synthetic: frozen'))
    vi.stubGlobal('fetch', publicFetch)
    await mount(); await desk.refreshPreview(); await desk.publish(); await desk.download('frozen'); await settle()
    expect(publicFetch).toHaveBeenCalledWith('https://synthetic.invalid/csp/publish/v1/synthetic-snapshot?token=synthetic-capability', { credentials: 'omit', redirect: 'error', cache: 'no-store', referrerPolicy: 'no-referrer' })
    expect(click).toHaveBeenCalledOnce(); expect(createObjectURL).toHaveBeenCalledOnce(); expect(revokeObjectURL).toHaveBeenCalledWith('blob:synthetic-config')
  })
  it('reconciles a lost publish response by known snapshot ID without repeating the POST', async () => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => { if (path === '/api/v1/publications') throw new Error('Lost response'); return original(path, init) })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(desk.publication.value?.state).toBe('active'); expect(desk.frozenURL.value).toBe('')
    await desk.publish(); expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
  })
  it.each([200, 201])('reconciles a malformed successful publication response (%s) and never permits resubmission', async status => {
    const original = fetcher.getMockImplementation()!
    let confirmed = false
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications') return new Response('{truncated', { status })
      if (path === '/api/v1/publications/synthetic-snapshot') return confirmed ? json(publication()) : json({}, 503)
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(desk.mutation.value).toBe('unconfirmed'); expect(desk.canPublish.value).toBe(false); expect(desk.frozenURL.value).toBe('')
    await desk.publish(); expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
    confirmed = true; await desk.retryConfirmation()
    expect(desk.publication.value?.state).toBe('active'); expect(desk.mutation.value).toBe('idle'); expect(desk.frozenURL.value).toBe('')
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications/synthetic-snapshot')).toHaveLength(2)
  })
  it('quarantines and reconciles a revoke whose successful response is malformed', async () => {
    const original = fetcher.getMockImplementation()!
    let revoked = false; let readsAvailable = true
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/synthetic-snapshot/revoke') { revoked = true; readsAvailable = false; return new Response('not-json') }
      if (path === '/api/v1/publications/synthetic-snapshot') return readsAvailable ? json(publication(revoked ? 'revoked' : 'active')) : json({}, 503)
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish(); expect(desk.frozenURL.value).not.toBe('')
    await desk.revoke(); expect(desk.mutation.value).toBe('unconfirmed'); expect(desk.frozenURL.value).toBe('')
    await desk.revoke(); expect(fetcher.mock.calls.filter(([path]) => String(path).endsWith('/revoke'))).toHaveLength(1)
    readsAvailable = true; await desk.retryConfirmation()
    expect(desk.publication.value?.state).toBe('revoked'); expect(desk.frozenURL.value).toBe(''); expect(desk.mutation.value).toBe('idle')
  })
  it('recognizes a canonical draft and generates a distinct snapshot without replaying or losing the earlier attempt', async () => {
    const original = fetcher.getMockImplementation()!
    let previewCalls = 0; let oldState = 'draft'
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications') throw new TypeError('Never reached activation')
      if (path === '/api/v1/publications/preview') { previewCalls++; return json({ ...preview(), snapshot_id: previewCalls === 1 ? 'synthetic-snapshot' : 'synthetic-fresh' }) }
      if (path === '/api/v1/publications/synthetic-snapshot') return json(publication(oldState))
      if (path === '/api/v1/publications/synthetic-snapshot/revoke') { oldState = 'revoked'; return json({ state: oldState }) }
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(desk.publication.value?.state).toBe('draft'); expect(desk.mutation.value).toBe('draft'); expect(desk.actionFailure.value).toBe('draftObserved')
    const originalPreview = desk.preview.value
    await desk.publish(); expect(desk.canPublish.value).toBe(false)
    await desk.regenerateDraft()
    expect(desk.preview.value?.snapshot_id).toBe('synthetic-fresh'); expect(desk.canPublish.value).toBe(true)
    expect(desk.retainedAttempts.value[0]?.preview).toBe(originalPreview)
    expect(desk.retainedAttempts.value[0]?.publication.id).toBe('synthetic-snapshot')
    // The old activation may still arrive after the draft read. Reopening reads it,
    // never repeats its publication POST, and still offers explicit revocation.
    oldState = 'active'; await desk.inspectRetained('synthetic-snapshot')
    expect(desk.publication.value?.state).toBe('active'); expect(desk.preview.value).toBe(originalPreview)
    expect(desk.frozenURL.value).toBe(''); await desk.revoke(); expect(desk.publication.value?.state).toBe('revoked')
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
  })
  it.each(['base', 'mode'] as const)('invalidates an existing clipboard fallback when %s refetch fails with retained data', async field => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('Denied')) } })
    await mount(); await desk.copy(desk.liveURL.value); expect(desk.manualCopy.value).not.toBe('')
    const original = fetcher.getMockImplementation()!
    const endpoint = field === 'base' ? '/api/v1/settings/public-base-url' : '/api/v1/settings/auth'
    fetcher.mockImplementation(async (path, init) => path === endpoint ? json({}, 403) : original(path, init))
    await desk[field].refetch(); await nextTick()
    expect(desk[field].data.value).toBeDefined(); expect(desk.deliveryReady.value).toBe(false)
    expect(desk.manualCopy.value).toBe(''); expect(desk.copied.value).toBe(false)
  })
  it.each(['resolve', 'reject'] as const)('ignores a late clipboard %s from an obsolete delivery address', async result => {
    let resolve!: () => void; let reject!: (reason: Error) => void
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(() => new Promise<void>((done, fail) => { resolve = done; reject = fail })) } })
    await mount(); const oldURL = desk.liveURL.value; const pending = desk.copy(oldURL)
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => path === '/api/v1/settings/public-base-url' ? json({ public_base_url: 'https://changed.invalid/csp' }) : original(path, init))
    await desk.base.refetch(); await nextTick(); expect(desk.liveURL.value).not.toBe(oldURL)
    if (result === 'resolve') resolve(); else reject(new Error('Denied'))
    await pending; expect(desk.manualCopy.value).toBe(''); expect(desk.copied.value).toBe(false)
  })
  it.each(['resolve', 'reject'] as const)('invalidates a late public-workspace clipboard %s when the saved base changes but its URL stays identical', async result => {
    let resolve!: () => void; let reject!: (reason: Error) => void
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(() => new Promise<void>((done, fail) => { resolve = done; reject = fail })) } })
    await mount()
    client.setQueryData(['exports', 'base', session.epoch.value], window.location.origin); await nextTick()
    const originalURL = desk.liveURL.value
    const pending = desk.copy(originalURL)
    // Empty saved base and an explicit current origin produce the same public URL,
    // but the old clipboard request still belongs to the previous delivery settings.
    client.setQueryData(['exports', 'base', session.epoch.value], ''); await nextTick()
    expect(desk.deliveryReady.value).toBe(true); expect(desk.liveURL.value).toBe(originalURL)
    if (result === 'resolve') resolve(); else reject(new Error('Denied'))
    await pending; expect(desk.manualCopy.value).toBe(''); expect(desk.copied.value).toBe(false)
  })
  it.each(['base', 'mode'] as const)('quarantines a frozen-link fallback and pending copy when public %s becomes unavailable', async field => {
    const clipboard = vi.fn<(text: string) => Promise<void>>().mockRejectedValue(new Error('Denied'))
    let reject!: (reason: Error) => void
    vi.stubGlobal('navigator', { clipboard: { writeText: clipboard } })
    await mount(); await desk.refreshPreview(); await desk.publish()
    const oldURL = desk.frozenURL.value; await desk.copy(oldURL); expect(desk.manualCopy.value).toBe(oldURL)
    clipboard.mockImplementationOnce(() => new Promise<void>((_done, fail) => { reject = fail }))
    const pending = desk.copy(oldURL)
    const original = fetcher.getMockImplementation()!
    const endpoint = field === 'base' ? '/api/v1/settings/public-base-url' : '/api/v1/settings/auth'
    fetcher.mockImplementation(async (path, init) => path === endpoint ? json({}, 503) : original(path, init))
    await desk[field].refetch(); await nextTick()
    expect(desk[field].data.value).toBeDefined(); expect(desk.frozenURL.value).toBe('')
    expect(desk.manualCopy.value).toBe(''); reject(new Error('Denied')); await pending
    expect(desk.manualCopy.value).toBe(''); expect(desk.copied.value).toBe(false)
  })
  it('clears target-bound data synchronously and fences a pending clipboard completion', async () => {
    let resolve!: () => void
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(() => new Promise<void>(done => { resolve = done })) } })
    await mount(); await desk.refreshPreview(); await desk.publish(); desk.secret.value = 'synthetic-secret'
    const pending = desk.copy(desk.frozenURL.value)
    desk.target.value = 'surge'
    expect(desk.preview.value).toBeUndefined(); expect(desk.publication.value).toBeUndefined()
    expect(desk.secret.value).toBe(''); expect(desk.frozenURL.value).toBe('')
    resolve(); await pending; expect(desk.copied.value).toBe(false); expect(desk.manualCopy.value).toBe('')
  })
  it.each([408, 499])('reconciles an HTTP %s publish without unlocking a second POST', async status => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => path === '/api/v1/publications' ? json({}, status) : original(path, init))
    await mount(); await desk.refreshPreview(); await desk.publish(); await desk.publish()
    expect(desk.publication.value?.state).toBe('active'); expect(desk.frozenURL.value).toBe('')
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications/synthetic-snapshot')).toHaveLength(1)
  })
  it.each([408, 499])('keeps an HTTP %s revoke quarantined even if the first canonical read still reports active', async status => {
    const original = fetcher.getMockImplementation()!
    let revoked = false
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/synthetic-snapshot/revoke') return json({}, status)
      if (path === '/api/v1/publications/synthetic-snapshot') return json(publication(revoked ? 'revoked' : 'active'))
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(desk.frozenURL.value).not.toBe(''); await desk.revoke()
    expect(desk.publication.value?.state).toBe('active'); expect(desk.mutation.value).toBe('unconfirmed')
    expect(desk.frozenURL.value).toBe(''); await desk.revoke()
    revoked = true; await desk.retryConfirmation()
    expect(desk.publication.value?.state).toBe('revoked'); expect(desk.frozenURL.value).toBe('')
    expect(fetcher.mock.calls.filter(([path]) => String(path).endsWith('/revoke'))).toHaveLength(1)
  })
  it.each(['id', 'snapshot_digest', 'content_digest', 'target'] as const)('keeps an accepted write quarantined when canonical %s does not match the frozen preview', async field => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/synthetic-snapshot') {
        const data = publication(); data.publication[field] = 'mismatch'; return json(data)
      }
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    expect(desk.mutation.value).toBe('unconfirmed'); expect(desk.frozenURL.value).toBe(''); expect(desk.canPublish.value).toBe(false)
    await desk.publish(); expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
  })
  it('retains the draft when regeneration returns the same ID, then recovers only through a distinct snapshot', async () => {
    const original = fetcher.getMockImplementation()!
    let fresh = false
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications') throw new TypeError('Undelivered')
      if (path === '/api/v1/publications/synthetic-snapshot') return json(publication('draft'))
      if (path === '/api/v1/publications/preview' && fresh) return json({ ...preview(), snapshot_id: 'synthetic-fresh' })
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    const savedPreview = desk.preview.value
    await desk.regenerateDraft()
    expect(desk.mutation.value).toBe('draft'); expect(desk.preview.value).toBe(savedPreview)
    expect(desk.retainedAttempts.value).toEqual([]); expect(desk.canPublish.value).toBe(false)
    fresh = true; await desk.regenerateDraft()
    expect(desk.preview.value?.snapshot_id).toBe('synthetic-fresh'); expect(desk.canPublish.value).toBe(true)
    expect(desk.retainedAttempts.value[0]?.publication.id).toBe('synthetic-snapshot')
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
  })
  it('does not interrupt draft regeneration with another confirmation read', async () => {
    const original = fetcher.getMockImplementation()!
    let resolve!: (response: Response) => void; let regenerating = false
    fetcher.mockImplementation((path, init) => {
      if (path === '/api/v1/publications') return Promise.reject(new TypeError('Undelivered'))
      if (path === '/api/v1/publications/synthetic-snapshot') return Promise.resolve(json(publication('draft')))
      if (path === '/api/v1/publications/preview' && regenerating) return new Promise(done => { resolve = done })
      return original(path, init)
    })
    await mount(); await desk.refreshPreview(); await desk.publish()
    regenerating = true; const pending = desk.regenerateDraft(); await desk.retryConfirmation()
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications/synthetic-snapshot')).toHaveLength(1)
    resolve(json({ ...preview(), snapshot_id: 'synthetic-fresh' })); await pending
    expect(desk.mutation.value).toBe('idle'); expect(desk.preview.value?.snapshot_id).toBe('synthetic-fresh')
    expect(desk.canPublish.value).toBe(true)
  })
  it('does not treat the server idempotency sentinel as an export capability', async () => {
    expect(() => publicationPath(publication('active', 'active'), 'synthetic-snapshot')).toThrow()
    expect(() => publicationPath({ export_url: 'https://evil.invalid/publish/v1/synthetic-snapshot?token=synthetic' }, 'synthetic-snapshot')).toThrow()
  })
  it('keeps the last valid preview on rejection, strips secret diagnostic prose and never accepts mismatched targets', async () => {
    await mount(); await desk.refreshPreview()
    expect(JSON.stringify(desk.preview.value)).not.toContain('raw-secret')
    expect(JSON.stringify(desk.preview.value)).not.toContain('never render secret')
    expect(() => readPreview(preview('surge'), 'mihomo')).toThrow()
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (path, init) => path === '/api/v1/publications/preview' ? new Response(JSON.stringify({ code: 'publication_preflight_rejected', diagnostics: [{ code: 'filtered_nodes_empty', message: 'secret' }] }), { status: 409 }) : original(path, init))
    await desk.refreshPreview(); expect(desk.preview.value?.snapshot_id).toBe('synthetic-snapshot'); expect(desk.actionFailure.value).toBe('conflict'); expect(desk.diagnostics.value).toEqual([{ code: 'filtered_nodes_empty' }])
  })
  it('rejects a delayed preview after logout even if the fetch implementation ignores abort', async () => {
    let resolve!: (response: Response) => void
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation((path, init) => path === '/api/v1/publications/preview' ? new Promise(done => { resolve = done }) : original(path, init))
    await mount(); const pending = desk.refreshPreview(); await session.logout(); resolve(json(preview())); await pending
    expect(desk.preview.value).toBeUndefined(); expect(desk.publication.value).toBeUndefined(); expect(desk.previewBusy.value).toBe(false)
  })
})
