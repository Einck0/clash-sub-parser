// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { createApplication } from '../../app/bootstrap'

const json = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
const draft = (id: string) => ({ snapshot_id: id, target: 'mihomo', snapshot_digest: 'synthetic-snapshot-digest', content_digest: 'synthetic-content-digest', content: 'synthetic: content', content_type: 'text/plain', filename: 'synthetic.yaml', manifest: { node_count: 1, excluded_count: 0, excluded: [] }, diagnostics: [] })
const publication = (id: string, state: string) => ({ publication: { id, state, target: 'mihomo', snapshot_digest: 'synthetic-snapshot-digest', content_digest: 'synthetic-content-digest', created_at: '2026-12-06T00:00:00Z' }, export_url: `/publish/v1/${id}?token=synthetic-capability` })

describe('assembled export workspace repair journeys', () => {
  let runtime: ReturnType<typeof createApplication> | undefined
  let host: HTMLDivElement
  let fetcher: ReturnType<typeof vi.fn<typeof fetch>>
  beforeEach(() => {
    localStorage.clear(); sessionStorage.clear()
    host = document.createElement('div'); document.body.append(host)
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('PointerEvent', MouseEvent)
    fetcher = vi.fn<typeof fetch>().mockImplementation(async path => {
      if (path === '/api/v1/auth/status') return json({ mode: 'open', authenticated: true, subject: 'admin' })
      if (path === '/api/v1/settings/auth') return json({ export_mode: 'open' })
      if (path === '/api/v1/settings/public-base-url') return json({ public_base_url: 'https://synthetic.invalid/csp' })
      throw new Error('Unexpected synthetic endpoint')
    })
  })
  afterEach(() => { runtime?.app.unmount(); runtime = undefined; host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals() })
  function button(label: string, root: ParentNode = host): HTMLButtonElement {
    const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.trim() === label)
    if (!found) throw new Error(`Missing test control: ${label}`)
    return found
  }
  async function mount() {
    runtime = createApplication({ history: createMemoryHistory(), fetcher, locale: 'en-US' })
    runtime.queryClient.setDefaultOptions({ queries: { retry: false } })
    await runtime.router.push('/exports?context=kept'); await runtime.router.isReady(); runtime.app.mount(host)
    await vi.waitFor(() => expect(button('Copy live link').disabled).toBe(false))
  }

  it('offers a usable distinct draft and retains the undelivered attempt for later inspection and confirmed revocation', async () => {
    const original = fetcher.getMockImplementation()!
    let previews = 0; let oldState = 'draft'
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/preview') return json(draft(`synthetic-${++previews}`))
      if (path === '/api/v1/publications') throw new TypeError('Undelivered synthetic activation')
      if (path === '/api/v1/publications/synthetic-1') return json(publication('synthetic-1', oldState))
      if (path === '/api/v1/publications/synthetic-1/revoke') { oldState = 'revoked'; return new Response('truncated-success') }
      return original(path, init)
    })
    await mount()
    button('Generate preview').click()
    await vi.waitFor(() => expect(button('Freeze this snapshot').disabled).toBe(false))
    button('Freeze this snapshot').click()
    await vi.waitFor(() => expect(host.textContent).toContain('Draft — observed by the server'))
    expect(button('Freeze this snapshot').disabled).toBe(true)
    expect(button('Generate a different snapshot').disabled).toBe(false)
    button('Generate a different snapshot').click()
    await vi.waitFor(() => expect(button('Freeze this snapshot').disabled).toBe(false))
    expect(host.textContent).toContain('synthetic-2'); expect(host.textContent).toContain('Earlier unresolved attempts')
    expect(runtime!.router.currentRoute.value.fullPath).toBe('/exports?context=kept')
    oldState = 'active'; button('Inspect this earlier attempt').click()
    await vi.waitFor(() => expect(host.textContent).toContain('Active — confirmed by the server'))
    expect(host.textContent).toContain('A state read cannot recover a one-time export token.')
    expect(button('Copy frozen link').disabled).toBe(true)
    button('Revoke publication').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
    button('Revoke frozen link', document.querySelector('[role="dialog"]')!).click()
    await vi.waitFor(() => expect(host.textContent).toContain('Revoked — confirmed by the server'))
    expect(button('Copy frozen link').disabled).toBe(true)
    button('Start another snapshot').click(); await nextTick()
    expect(button('Generate preview').disabled).toBe(false)
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
    expect(fetcher.mock.calls.filter(([path]) => String(path).endsWith('/revoke'))).toHaveLength(1)
  })

  it.each([
    ['base', 'resolve'], ['base', 'reject'], ['mode', 'resolve'], ['mode', 'reject'],
  ] as const)('does not restore public manual-copy content after a %s change and late clipboard %s', async (field, result) => {
    let resolve!: () => void; let reject!: (reason: Error) => void
    const clipboard = vi.fn<(text: string) => Promise<void>>().mockRejectedValue(new Error('Denied'))
    vi.stubGlobal('navigator', { clipboard: { writeText: clipboard } })
    await mount(); button('Copy live link').click()
    await vi.waitFor(() => expect(host.querySelector('textarea')?.value).toBe('https://synthetic.invalid/csp/clash'))
    clipboard.mockImplementationOnce(() => new Promise<void>((done, fail) => { resolve = done; reject = fail }))
    button('Copy live link').click(); await nextTick()
    expect(host.querySelector('textarea')).toBeNull()
    runtime!.queryClient.setQueryData(['exports', field, runtime!.session.epoch.value], field === 'base' ? 'https://changed.invalid/csp' : 'protected')
    await nextTick()
    if (result === 'resolve') resolve(); else reject(new Error('Denied'))
    await vi.waitFor(() => expect(clipboard).toHaveBeenCalledTimes(2)); await nextTick()
    expect(host.querySelector('textarea')).toBeNull(); expect(host.textContent).not.toContain('Copied')
    expect(host.textContent).toContain(field === 'base' ? 'https://changed.invalid/csp' : 'Protected — export secret required')
    expect(runtime!.router.currentRoute.value.fullPath).toBe('/exports?context=kept')
  })

  it.each(['base', 'mode'] as const)('removes a rendered public clipboard fallback when %s refetch fails with retained data', async field => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('Denied')) } })
    await mount(); button('Copy live link').click()
    await vi.waitFor(() => expect(host.querySelector('textarea')?.value).toBe('https://synthetic.invalid/csp/clash'))
    const original = fetcher.getMockImplementation()!
    const endpoint = field === 'base' ? '/api/v1/settings/public-base-url' : '/api/v1/settings/auth'
    fetcher.mockImplementation(async (path, init) => path === endpoint ? json({}, 503) : original(path, init))
    const key = ['exports', field, runtime!.session.epoch.value]
    await runtime!.queryClient.refetchQueries({ queryKey: key, exact: true }); await nextTick()
    expect(runtime!.queryClient.getQueryData(key)).toBeDefined()
    expect(button('Copy live link').disabled).toBe(true); expect(host.querySelector('textarea')).toBeNull()
  })
})
