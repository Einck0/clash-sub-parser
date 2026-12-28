// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { ApiError, api } from '@/api/client'
import { session } from '@/features/auth/session'
import { locale } from '@/locale'
import LiveLinks from './LiveLinks.vue'
import { links, prepare, revoke } from './delivery'
import Preview from './Preview.vue'

const preview = {
  target: 'mihomo',
  snapshot_digest: 'sd-1',
  content_digest: 'cd-1',
  content: 'mixed-port: 7890\n',
  content_type: 'application/x-yaml',
  filename: 'mihomo.yaml',
  manifest: {
    node_count: 2,
    excluded_count: 0,
    included: [{ node_id: 'node-1' }, { node_id: 'node-2' }],
  },
  diagnostics: [],
}

function abortController() {
  return new AbortController()
}

async function flush() {
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
}

describe('publication delivery API boundary', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('prepare posts preflight then preview with exact target payloads and returns raw preview', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [], snapshot_digest: 'sd-1' })
      .mockResolvedValueOnce(preview)
    const signal = abortController().signal

    const result = await prepare('mihomo', false, signal)

    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', { target: 'mihomo' }, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', { target: 'mihomo' }, { signal })
    expect(result).toEqual(preview)
    expect(result.snapshot_digest).toBe('sd-1')
    expect(result.content_digest).toBe('cd-1')
    expect(result.content).toContain('mixed-port')
    expect(result.manifest.node_count).toBe(2)
  })

  it('prepare sends the same prune-enabled payload to preflight and preview for Mihomo', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce({ ...preview, target: 'mihomo' })
    const signal = abortController().signal

    await prepare('mihomo', true, signal)

    const payload = { target: 'mihomo', prune_unavailable_optional_groups: true }
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', payload, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', payload, { signal })
  })

  it.each(['singbox', 'surge', 'qx'] as const)('does not send prune for %s even when prune is requested', async target => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target, diagnostics: [] })
      .mockResolvedValueOnce({ ...preview, target })
    const signal = abortController().signal

    await prepare(target, true, signal)

    const payload = { target }
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', payload, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', payload, { signal })
  })

  it('prepare blocks on preflight forbidden without calling preview', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({
        allowed: false,
        target: 'mihomo',
        diagnostics: [{ severity: 'error', code: 'risk_blocked', message: 'Blocked by policy' }],
      })

    await expect(prepare('mihomo', false, abortController().signal)).rejects.toThrow()
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/v1/publications/preflight',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
  })

  it('prepare propagates preview rejection without retrying', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockRejectedValueOnce(new ApiError(422, 'capability_validation_failed', 'unsupported target capability'))

    await expect(prepare('mihomo', false, abortController().signal)).rejects.toMatchObject({
      status: 422,
      code: 'capability_validation_failed',
    })
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(
      1,
      '/api/v1/publications/preflight',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
    expect(post).toHaveBeenNthCalledWith(
      2,
      '/api/v1/publications/preview',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
  })

  it.each([
    ['mihomo', 'mihomo.yaml', 'mixed-port: 7890\n'],
    ['singbox', 'sing-box.json', '{"outbounds":[]}'],
    ['surge', 'surge.conf', '[General]\n'],
    ['qx', 'quantumult-x.conf', '[general]\n'],
  ] as const)('prepares %s', async (target, filename, content) => {
    const signal = new AbortController().signal
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ target, allowed: true })
      .mockResolvedValueOnce({ ...preview, target, content, filename, content_digest: `cd-${target}` })
    const result = await prepare(target, false, signal)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', { target }, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', { target }, { signal })
    expect(post).toHaveBeenCalledTimes(2)
    expect(result).toMatchObject({ target, content, filename, content_digest: `cd-${target}` })
  })

  it('revokes a live link', async () => {
    const signal = new AbortController().signal
    const post = vi.spyOn(api, 'post').mockResolvedValueOnce(undefined)
    const get = vi.spyOn(api, 'get')
    await revoke('link-1', signal)
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith('/api/v1/subscription-links/link-1/revoke', undefined, { signal })
    expect(get).not.toHaveBeenCalled()
  })
})

describe('LiveLinks name search routing safety', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  let router: ReturnType<typeof createRouter>

  beforeEach(() => {
    vi.restoreAllMocks()
    root = document.createElement('div')
    document.body.append(root)
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    root.remove()
    vi.restoreAllMocks()
  })

  it('keeps pasted credential URLs out of the route and history, then resumes ordinary name search', async () => {
    const fixtures = [
      { id: 'link-alpha', target: 'mihomo', label: 'Alpha office', is_default: false, state: 'active', created_at: '2026-12-27T10:00:00Z', updated_at: '2026-12-27T10:00:00Z' },
      { id: 'link-beta', target: 'singbox', label: 'Beta lab', is_default: false, state: 'active', created_at: '2026-12-27T10:01:00Z', updated_at: '2026-12-27T10:01:00Z' },
    ]
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === links) return structuredClone(fixtures)
      throw new Error(`unexpected GET ${path}`)
    })
    router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/publications', name: 'publications', component: LiveLinks }],
    })
    await router.push('/publications')
    await router.isReady()
    app = createApp({ render: () => h(RouterView) })
    app.use(router)
    app.mount(root)
    await vi.waitFor(() => expect(root.textContent).toContain('Beta lab'))

    const search = root.querySelector<HTMLInputElement>('input[type="search"]')!
    search.value = 'Alpha'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.name).toBe('Alpha'))
    expect(root.textContent).toContain('Alpha office')
    expect(root.textContent).not.toContain('Beta lab')

    const pastedAddress = 'https://example.invalid/subscribe/v1/link-alpha?token=synthetic-only-token'
    search.value = pastedAddress
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(router.currentRoute.value.query.name).toBe('Alpha')
    expect(router.currentRoute.value.fullPath).not.toContain(pastedAddress)
    expect(router.currentRoute.value.fullPath).not.toContain('synthetic-only-token')
    expect(router.options.history.location).not.toContain(pastedAddress)
    expect(router.options.history.location).not.toContain('synthetic-only-token')

    search.value = 'Beta'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.name).toBe('Beta'))
    expect(root.textContent).toContain('Beta lab')
    expect(root.textContent).not.toContain('Alpha office')
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(0)
  })
})

describe('LiveLinks user actions', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  let router: ReturnType<typeof createRouter>
  let clipboardDescriptor: PropertyDescriptor | undefined
  const originalLocale = locale.value
  async function click(element: HTMLElement) { element.click(); await flush() }
  const active = (id: string, label: string, target = 'mihomo') => ({
    id, target, label, is_default: false, state: 'active' as const,
    created_at: '2026-12-28T10:00:00Z', updated_at: '2026-12-28T10:00:00Z',
  })
  async function mountLinks() {
    router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/publications', component: LiveLinks }] })
    await router.push('/publications')
    await router.isReady()
    app = createApp({ render: () => h(RouterView) })
    app.use(router)
    app.mount(root)
    await vi.waitFor(() => expect(root.querySelector('.csp-list')).not.toBeNull())
    await flush()
  }
  function button(label: string, scope: ParentNode = root) {
    const found = [...scope.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.trim().includes(label))
    if (!found) throw new Error(`Missing button: ${label}`)
    return found
  }
  function entry(id: string) {
    const found = root.querySelector<HTMLElement>(`[data-anchor="${id}"]`)
    if (!found) throw new Error(`Missing link row: ${id}`)
    return found
  }
  beforeEach(() => {
    vi.restoreAllMocks()
    locale.value = 'zh-CN'
    clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    root = document.createElement('div')
    document.body.append(root)
    vi.spyOn(api, 'get').mockRejectedValue(new Error('unexpected GET'))
    vi.spyOn(api, 'post').mockRejectedValue(new Error('unexpected POST'))
    vi.spyOn(api, 'patch').mockRejectedValue(new Error('unexpected PATCH'))
  })
  afterEach(() => {
    app?.unmount()
    app = undefined
    root.remove()
    if (clipboardDescriptor) Object.defineProperty(navigator, 'clipboard', clipboardDescriptor)
    else Reflect.deleteProperty(navigator, 'clipboard')
    clipboardDescriptor = undefined
    locale.value = originalLocale
    vi.restoreAllMocks()
  })

  it('creates a live link only on confirmation and reads the created row back', async () => {
    const created = active('new_link_1', 'Studio', 'singbox')
    vi.mocked(api.get).mockResolvedValueOnce([]).mockResolvedValueOnce([created])
    vi.mocked(api.post).mockResolvedValueOnce(undefined)
    await mountLinks()
    await click(button('新建链接'))
    const dialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    const name = [...dialog.querySelectorAll<HTMLInputElement>('input')].find(input => input.type !== 'checkbox')!
    name.value = 'Studio'
    name.dispatchEvent(new Event('input', { bubbles: true }))
    const target = dialog.querySelector<HTMLSelectElement>('select')!
    target.value = 'singbox'
    target.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    expect(api.post).not.toHaveBeenCalled()
    await click(button('新建实时链接', dialog))
    await vi.waitFor(() => expect(entry('new_link_1').textContent).toContain('Studio'))
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.post).toHaveBeenCalledWith(links, { target: 'singbox', label: 'Studio', is_default: false }, { signal: expect.any(AbortSignal) })
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(api.get).toHaveBeenLastCalledWith(links, { signal: expect.any(AbortSignal) })
  })

  it('confirms rotation and revocation, posts the selected id, and removes actions after readback', async () => {
    const first = active('link_rotate', 'Rotate me')
    const revoked = { ...first, state: 'revoked' as const, revoked_at: '2026-12-28T11:00:00Z' }
    vi.mocked(api.get).mockResolvedValueOnce([first]).mockResolvedValueOnce([first]).mockResolvedValueOnce([revoked])
    vi.mocked(api.post).mockResolvedValueOnce(undefined).mockResolvedValueOnce(undefined)
    await mountLinks()
    await click(button('轮换', entry(first.id)))
    const rotateDialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    expect(api.post).not.toHaveBeenCalled()
    await click(button('轮换凭据', rotateDialog))
    await vi.waitFor(() => expect(api.get).toHaveBeenCalledTimes(2))
    expect(api.post).toHaveBeenNthCalledWith(1, `${links}/${first.id}/rotate-token`, undefined, { signal: expect.any(AbortSignal) })
    expect(entry(first.id).textContent).toContain('Rotate me')
    await click(button('撤销', entry(first.id)))
    const revokeDialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    expect(api.post).toHaveBeenCalledTimes(1)
    await click(button('撤销链接', revokeDialog))
    await vi.waitFor(() => expect(entry(first.id).textContent).toContain('已撤销'))
    expect(api.post).toHaveBeenNthCalledWith(2, `${links}/${first.id}/revoke`, undefined, { signal: expect.any(AbortSignal) })
    const revokedButtons = [...entry(first.id).querySelectorAll('button')].map(item => item.textContent).join(' ')
    expect(revokedButtons).not.toContain('复制链接')
    expect(revokedButtons).not.toContain('轮换')
    expect(revokedButtons).not.toContain('撤销')
    expect(api.get).toHaveBeenCalledTimes(3)
  })

  it('copies a credential URL only after explicit copy and never renders or routes its token', async () => {
    const item = active('safe_link', 'Clipboard only')
    vi.mocked(api.get).mockResolvedValueOnce([item])
    const writeText = vi.fn().mockRejectedValueOnce(new Error('clipboard denied')).mockResolvedValueOnce(undefined)
    const token = 'synthetic-secret-token'
    const path = `/subscribe/v1/${item.id}?token=${encodeURIComponent(token)}`
    const response = { id: item.id, target: item.target, token, path, public_base_url: `${window.location.origin}/base` }
    vi.mocked(api.post).mockResolvedValueOnce(response).mockResolvedValueOnce(response)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    await mountLinks()
    expect(api.post).not.toHaveBeenCalled()
    await click(button('复制链接', entry(item.id)))
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledTimes(1))
    expect(api.post).toHaveBeenCalledWith(`${links}/${item.id}/copy`, undefined, { signal: expect.any(AbortSignal) })
    expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/base${path}`)
    expect(root.textContent).not.toContain(token)
    expect(root.textContent).not.toContain('已复制专属实时链接')
    expect(router.currentRoute.value.fullPath).not.toContain(token)
    expect(window.location.href).not.toContain(token)

    await vi.waitFor(() => expect(button('复制链接', entry(item.id)).disabled).toBe(false))
    await click(button('复制链接', entry(item.id)))
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledTimes(2))
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(writeText).toHaveBeenNthCalledWith(2, `${window.location.origin}/base${path}`)
    expect(root.textContent).toContain('已复制专属实时链接')
    expect(root.textContent).not.toContain(token)
    expect(router.currentRoute.value.fullPath).not.toContain(token)
  })

  it('locks writes after accepted write with failed readback, then refreshes by GET only', async () => {
    const before = active('readback_link', 'Before')
    const after = { ...before, label: 'After' }
    vi.mocked(api.get).mockResolvedValueOnce([before]).mockRejectedValueOnce(new Error('readback unavailable')).mockResolvedValueOnce([after])
    vi.mocked(api.patch).mockResolvedValueOnce(undefined)
    await mountLinks()
    await click(button('改名', entry(before.id)))
    const dialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    const input = dialog.querySelector<HTMLInputElement>('input')!
    input.value = 'After'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    await click(button('修改名称', dialog))
    await vi.waitFor(() => expect(root.textContent).toContain('操作已提交'))
    expect(button('新建链接').disabled).toBe(true)
    expect(api.patch).toHaveBeenCalledTimes(1)
    await click(button('刷新'))
    await vi.waitFor(() => expect(entry(before.id).textContent).toContain('After'))
    expect(api.patch).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(3)
    expect(button('新建链接').disabled).toBe(false)
  })

  it('does not repeat a write with unknown outcome and allows close then reload', async () => {
    const item = active('unknown_link', 'Unknown outcome')
    vi.mocked(api.get).mockResolvedValueOnce([item]).mockResolvedValueOnce([item])
    vi.mocked(api.post).mockRejectedValueOnce(new Error('connection lost'))
    await mountLinks()
    await click(button('轮换', entry(item.id)))
    const dialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    await click(button('轮换凭据', dialog))
    await vi.waitFor(() => expect(dialog.textContent).toContain('结果未知'))
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(button('轮换凭据', dialog).disabled).toBe(true)
    await click(button('关闭', dialog))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).toBeNull())
    expect(root.textContent).toContain('结果未知')
    await click(button('刷新'))
    await vi.waitFor(() => expect(entry(item.id).textContent).toContain('Unknown outcome'))
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(button('新建链接').disabled).toBe(false)
  })
})

describe('Preview view', () => {
  const targetData = {
    mihomo: ['mihomo.yaml', 'mixed-port: 7890\n'],
    singbox: ['sing-box.json', '{"outbounds":[]}'],
    surge: ['surge.conf', '[General]\n'],
    qx: ['quantumult-x.conf', '[general]\n'],
  } as const
  type Target = keyof typeof targetData
  const targets = Object.keys(targetData) as Target[]
  const result = (target: Target) => ({ ...preview, target, filename: targetData[target][0], content: targetData[target][1], content_digest: `cd-${target}` })
  let host: HTMLDivElement
  let app: ReturnType<typeof createApp>
  let originalGeneration = 0
  let createObjectURL = vi.fn((_blob: Blob) => 'blob:preview'), revokeObjectURL = vi.fn((_url: string) => {}), downloads: string[] = []
  function choose(target: Target) {
    const select = host.querySelector('select')!
    select.value = target
    select.dispatchEvent(new Event('change', { bubbles: true }))
  }
  async function request(target: Target) {
    choose(target)
    await flush()
    host.querySelector<HTMLButtonElement>('button[data-prepare]')!.click()
    await flush()
  }
  const readBlob = (blob: Blob) => new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsText(blob)
  })
  beforeEach(() => {
    originalGeneration = session.generation
    createObjectURL = vi.fn((_blob: Blob) => 'blob:preview')
    revokeObjectURL = vi.fn((_url: string) => {})
    vi.stubGlobal('URL', { createObjectURL, revokeObjectURL })
    downloads = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { downloads.push(this.download) })
    host = document.createElement('div'); document.body.appendChild(host); app = createApp(Preview); app.mount(host)
  })
  afterEach(() => {
    app.unmount(); host.remove(); session.generation = originalGeneration
    vi.restoreAllMocks(); vi.unstubAllGlobals()
  })
  it.each(targets)('has no preview before request for %s', async (target) => {
    const post = vi.spyOn(api, 'post')
    choose(target)
    await flush()
    expect(post).not.toHaveBeenCalled()
    expect(host.textContent).not.toContain(targetData[target][1])
    expect(host.querySelector('button[data-download]:not([disabled])')).toBeNull()
    expect(createObjectURL).not.toHaveBeenCalled()
  })
  it.each(targets)('renders and downloads %s without another request', async (target) => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ target, allowed: true })
      .mockResolvedValueOnce(result(target))
    await request(target)
    expect(host.querySelector('pre')?.textContent).toBe(targetData[target][1])
    expect(post).toHaveBeenCalledTimes(2)
    host.querySelector<HTMLButtonElement>('button[data-download]')!.click()
    await flush()
    expect(createObjectURL).toHaveBeenCalledTimes(1)
    const blob = createObjectURL.mock.calls[0]![0] as Blob
    expect(blob.type).toBe('application/octet-stream')
    expect(await readBlob(blob)).toBe(targetData[target][1])
    expect(downloads).toEqual([targetData[target][0]])
    expect(revokeObjectURL).toHaveBeenCalledTimes(1)
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:preview')
    expect(post).toHaveBeenCalledTimes(2)
  })
  it.each(['close', 'switch', 'session'] as const)('clears preview on %s', async (action) => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ target: 'mihomo', allowed: true })
      .mockResolvedValueOnce(result('mihomo'))
    await request('mihomo')
    expect(host.querySelector('pre')?.textContent).toBe(targetData.mihomo[1])
    if (action === 'close') host.querySelector<HTMLButtonElement>('button[data-close-preview]')!.click()
    else if (action === 'switch') choose('singbox')
    else session.generation += 1
    await flush()
    expect(host.textContent).not.toContain(targetData.mihomo[1])
    expect(host.querySelector('button[data-download]:not([disabled])')).toBeNull()
    expect(createObjectURL).not.toHaveBeenCalled()
    expect(post).toHaveBeenCalledTimes(2)
  })
  it('clears preview when refresh fails', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ target: 'mihomo', allowed: true })
      .mockResolvedValueOnce(result('mihomo'))
      .mockResolvedValueOnce({ target: 'mihomo', allowed: true })
      .mockRejectedValueOnce(new Error('refresh failed'))
    await request('mihomo')
    host.querySelector<HTMLButtonElement>('button[data-prepare]')!.click()
    await flush()
    expect(host.textContent).not.toContain(targetData.mihomo[1])
    expect(host.querySelector('button[data-download]:not([disabled])')).toBeNull()
    expect(post).toHaveBeenCalledTimes(4)
  })
  it.each(['switch', 'session'] as const)('discards a late reply after %s', async (action) => {
    let resolve!: (value: ReturnType<typeof result>) => void
    const pending = new Promise<ReturnType<typeof result>>((r) => { resolve = r })
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ target: 'mihomo', allowed: true })
      .mockReturnValueOnce(pending)
    await request('mihomo')
    if (action === 'switch') choose('singbox')
    else session.generation += 1
    await flush()
    resolve(result('mihomo'))
    await flush()
    expect(host.textContent).not.toContain(targetData.mihomo[1])
    expect(host.querySelector('button[data-download]:not([disabled])')).toBeNull()
    expect(post).toHaveBeenCalledTimes(2)
  })
})
