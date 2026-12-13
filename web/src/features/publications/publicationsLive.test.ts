// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import PublicationsView from './PublicationsView.vue'
import { clearPublicationCapabilities, usePublications } from './usePublications'
import { api, ApiError } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { setLocale } from '../../locales'

const clients = [
  { target: 'mihomo', path: '/clash' },
  { target: 'singbox', path: '/singbox' },
  { target: 'surge', path: '/surge' },
  { target: 'qx', path: '/qx' },
] as const

describe('Clean Minimal Client Subscriptions Specification (Zero-Overengineering)', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null
  let clipboardDescriptor: PropertyDescriptor | undefined

  async function selectClient(target: typeof clients[number]['target']) {
    const select = container.querySelector<HTMLSelectElement>('[data-testid="preview-target-select"]')!
    select.value = target
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await Promise.resolve()
    await nextTick()
    await Promise.resolve()
    await nextTick()
    expect(select.value).toBe(target)
    expect(container.querySelectorAll('[data-testid^="client-subscription-row-"]')).toHaveLength(1)
    expect(container.querySelector(`[data-testid="client-subscription-row-${target}"]`)).not.toBeNull()
  }

  beforeEach(() => {
    clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    container = document.createElement('div')
    document.body.appendChild(container)
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/settings/public-base-url') return { public_base_url: '' }
      if (path === '/api/v1/settings/auth') return { admin_mode: 'protected', export_mode: api.getAuthToken() ? 'protected' : 'open' }
      throw new Error('Unexpected request')
    })

    if (!HTMLDialogElement.prototype.showModal) {
      HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
        this.setAttribute('open', '')
        Object.defineProperty(this, 'open', { value: true, writable: true, configurable: true })
      }
    }
    if (!HTMLDialogElement.prototype.close) {
      HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
        this.removeAttribute('open')
        Object.defineProperty(this, 'open', { value: false, writable: true, configurable: true })
        this.dispatchEvent(new Event('close'))
      }
    }
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    if (clipboardDescriptor) Object.defineProperty(navigator, 'clipboard', clipboardDescriptor)
    else Reflect.deleteProperty(navigator, 'clipboard')
    document.body.innerHTML = ''
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  it('SC-MIN-01 & SC-MIN-05: Offers all four clients one at a time without UUIDs, state machines, or reset buttons', async () => {
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await nextTick()
    const select = container.querySelector<HTMLSelectElement>('[data-testid="preview-target-select"]')!
    expect(select.value).toBe('mihomo')
    expect(Array.from(select.options).map(option => option.value)).toEqual(clients.map(client => client.target))
    for (const client of clients) await selectClient(client.target)

    // Verifies no over-engineered elements exist
    expect(container.querySelector('[data-testid="reset-client-subscription-btn"]')).toBeNull()
    expect(container.querySelector('[data-testid="generation-warning-banner"]')).toBeNull()
    expect(container.querySelector('[data-testid="subscription-link-error"]')).toBeNull()
  })

  it.each([
    { locale: 'zh-CN' as const, update: '客户端刷新时获取最新已保存配置。', source: '更新订阅来源', copy: '复制实时链接', preview: '预览' },
    { locale: 'en-US' as const, update: 'Client refreshes use the latest saved configuration.', source: 'Update subscription sources', copy: 'Copy live link', preview: 'preview' },
  ])('keeps the $locale live tab focused on client refresh and copying, without snapshot instructions', async ({ locale, update, source, copy, preview }) => {
    setLocale(locale)
    const post = vi.spyOn(api, 'post')
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await selectClient('mihomo')

    const live = container.querySelector<HTMLElement>('[data-testid="export-live-panel"]')!
    expect(live.style.display).not.toBe('none')
    expect(live.textContent).toContain(update)
    expect(live.textContent).not.toContain(preview)
    const sourceLink = live.querySelector<HTMLAnchorElement>('[data-testid="update-subscription-sources"]')!
    expect(sourceLink.textContent).toBe(source)
    expect(sourceLink.getAttribute('href')).toBe('#/subscriptions')
    expect(live.querySelectorAll('button')).toHaveLength(1)
    expect(live.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!.textContent?.trim()).toBe(copy)
    expect(container.querySelector('[data-testid="generate-preview-btn"]')).toBeNull()
    expect(live.querySelector('[data-testid="live-credential-warning"]')).toBeNull()
    expect(post).not.toHaveBeenCalled()
  })

  it.each(clients)('SC-MIN-02 & SC-MIN-03: Open Mode displays and copies the exact $target URL without token', async ({ target, path }) => {
    localStorage.removeItem('csp_token')

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.assign(navigator, { clipboard: { writeText } })

    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)

    await Promise.resolve()
    await nextTick()

    await selectClient(target)
    const input = container.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!
    expect(input.value).toBe(`${window.location.origin}${path}`)
    expect(input.readOnly).toBe(true)
    expect(new URL(input.value).search).toBe('')
    const copy = container.querySelector<HTMLButtonElement>(`[data-testid-target="copy-client-subscription-${target}"]`)!
    expect(copy.disabled).toBe(false)
    copy.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText).toHaveBeenCalledWith(`${window.location.origin}${path}`)
    expect(toastStore.items.value.length).toBeGreaterThan(0)
    expect(toastStore.items.value[0].tone).toBe('success')
  })

  it.each(clients)('SC-MIN-02: Protected Mode uses the cached admin token for the exact $target URL', async ({ target, path }) => {
    localStorage.setItem('csp_token', 'my-admin-settings-secret')

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.assign(navigator, { clipboard: { writeText } })

    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)

    await Promise.resolve()
    await nextTick()

    await selectClient(target)
    const expected = `${window.location.origin}${path}?token=my-admin-settings-secret`
    const input = container.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!
    expect(input.value).toBe('')
    expect(input.type).toBe('password')
    container.querySelector<HTMLButtonElement>('[data-testid="reveal-live-url"]')!.click()
    await nextTick()
    expect(input.type).toBe('text')
    expect(input.value).toBe(expected)
    container.querySelector<HTMLButtonElement>('[data-testid="export-snapshot-tab"]')!.click()
    await nextTick()
    expect(input.type).toBe('password')
    expect(input.value).toBe('')
    container.querySelector<HTMLButtonElement>('[data-testid="export-live-tab"]')!.click()
    await nextTick()
    expect(container.querySelector('[data-testid="live-credential-warning"]')?.textContent).toContain('请勿公开')
    expect(container.textContent).not.toContain('my-admin-settings-secret')
    const copy = container.querySelector<HTMLButtonElement>(`[data-testid-target="copy-client-subscription-${target}"]`)!
    expect(copy.disabled).toBe(false)
    copy.click()
    await nextTick()
    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText).toHaveBeenCalledWith(expected)
    expect(localStorage.getItem('csp_token')).toBe('my-admin-settings-secret')
    expect(api.get).toHaveBeenCalledWith('/api/v1/settings/auth')
  })

  it.each(clients)('SC-MIN-04: Opens a readonly manual fallback for the exact protected $target URL', async ({ target, path }) => {
    localStorage.setItem('csp_token', 'fallback-token-456')

    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockRejectedValue(new Error('Clipboard permission denied')),
      },
    })

    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)

    await Promise.resolve()
    await nextTick()

    await selectClient(target)
    const copy = container.querySelector<HTMLButtonElement>(`[data-testid-target="copy-client-subscription-${target}"]`)!
    expect(copy.disabled).toBe(false)
    copy.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const textarea = container.querySelector('[data-testid="manual-copy-textarea"]') as HTMLTextAreaElement
    expect(textarea).not.toBeNull()
    const expected = `${window.location.origin}${path}?token=fallback-token-456`
    expect(textarea.value).toBe(expected)
    expect(textarea.readOnly).toBe(true)
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(textarea.value)
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(false)

    const dialog = textarea.closest<HTMLDialogElement>('dialog')!
    expect(dialog.open).toBe(true)
    dialog.querySelector<HTMLButtonElement>('[data-testid="modal-dialog-close"]')!.click()
    await nextTick()
    await nextTick()
    expect(dialog.open).toBe(false)
    expect(textarea.value).toBe('')
    vi.mocked(navigator.clipboard.writeText).mockResolvedValueOnce(undefined)
    copy.click()
    await Promise.resolve()
    await nextTick()
    expect(navigator.clipboard.writeText).toHaveBeenLastCalledWith(expected)
    expect(copy.textContent).toContain('已复制')
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(true)
    expect(dialog.open).toBe(false)
  })

  it('does not disclose a late clipboard fallback after leaving and returning to live links', async () => {
    localStorage.setItem('csp_token', 'synthetic-token')
    let reject!: (error: Error) => void
    const writeText = vi.fn(() => new Promise<void>((_resolve, fail) => { reject = fail }))
    Object.assign(navigator, { clipboard: { writeText } })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await selectClient('mihomo')
    const click = (id: string) => container.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!.click()
    await vi.waitFor(() => expect(container.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!.disabled).toBe(false))
    click('copy-client-subscription-btn')
    click('export-snapshot-tab')
    await nextTick()
    click('export-live-tab')
    reject(new Error('Clipboard denied'))
    await Promise.resolve()
    await nextTick()
    const manual = container.querySelector<HTMLTextAreaElement>('[data-testid="manual-copy-textarea"]')!
    expect(manual.value).toBe('')
    expect(manual.closest('dialog')!.open).toBe(false)
  })

  it('allows a new session to retry while an old address read is pending and ignores the stale result', async () => {
    let finish!: (value: { public_base_url: string }) => void
    vi.mocked(api.get).mockResolvedValueOnce({ export_mode: 'open' })
      .mockImplementationOnce(() => new Promise<{ public_base_url: string }>(resolve => { finish = resolve }))
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    clearPublicationCapabilities()
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="live-link-unavailable"] button')!.click()
    const input = container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')!
    await vi.waitFor(() => expect(input.value).toBe(`${location.origin}/clash`))
    finish({ public_base_url: 'https://old.example.test/' })
    await selectClient('surge')
    expect(input.value).toBe(`${location.origin}/surge`)
  })

  it('requires approval of the displayed external destination and never requests it with the admin credential', async () => {
    const base = 'https://client.example.test:8443/edge/prefix'
    localStorage.setItem('csp_token', 'synthetic-admin')
    vi.mocked(api.get).mockImplementation(async path => path === '/api/v1/settings/public-base-url'
      ? { public_base_url: `${base}/` } : { admin_mode: 'protected', export_mode: 'protected' })
    const fetch = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('Unexpected request'))
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.assign(navigator, { clipboard: { writeText } })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await selectClient('surge')
    await vi.waitFor(() => expect(container.querySelector('[data-testid="approve-export-destination"]')).not.toBeNull())
    const approve = container.querySelector<HTMLInputElement>('[data-testid="approve-export-destination"]')!
    const copy = container.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!
    const destination = container.querySelector('[data-testid="live-destination"]')!
    expect(destination.querySelector('span')?.textContent?.trim()).toBeTruthy()
    expect(destination.querySelector('bdi')?.textContent).toBe(`${base}/surge`)
    expect(destination.textContent).not.toContain('?token=')
    expect(container.querySelector('[data-testid="reveal-live-url"]')).toBeNull()
    expect(copy.disabled).toBe(true)
    approve.click()
    await nextTick()
    expect(container.innerHTML).not.toContain('synthetic-admin')
    expect(writeText).not.toHaveBeenCalled()
    copy.click()
    await nextTick()
    expect(writeText).toHaveBeenCalledWith(`${base}/surge?token=synthetic-admin`)
    let reject!: (reason: Error) => void
    writeText.mockImplementationOnce(() => new Promise<void>((_resolve, fail) => { reject = fail }))
    copy.click()
    approve.click()
    reject(new Error('Denied'))
    await Promise.resolve()
    await nextTick()
    expect(container.querySelector<HTMLTextAreaElement>('[data-testid="manual-copy-textarea"]')!.value).toBe('')
    expect(copy.disabled).toBe(true)
    approve.click()
    await selectClient('qx')
    expect(container.querySelector('[data-testid="live-destination"]')?.textContent).toContain(`${base}/qx`)
    expect(container.querySelector<HTMLInputElement>('[data-testid="approve-export-destination"]')!.checked).toBe(false)
    expect(copy.disabled).toBe(true)
    expect(container.querySelector('[data-testid="reveal-live-url"]')).toBeNull()
    copy.click()
    expect(writeText).toHaveBeenCalledTimes(2)
    expect(api.get).toHaveBeenCalledTimes(2)
    await expect(usePublications().downloadDirectConfig('qx', { origin: base })).rejects.toThrow('console origin')
    expect(fetch).not.toHaveBeenCalled()
  })

  it.each([undefined, null, ' ', '//other.test', 'javascript:alert(1)', 'https://user:pass@other.test',
    'https://other.test/?token=synthetic-leak', 'https://other.test/#fragment', 'https://other.test/edge/../',
    'https://other.test\\@host.test', 'https:///missing-authority',
  ])('does not substitute the console origin for a malformed public setting (%#)', async value => {
    vi.mocked(api.get).mockImplementation(async path => path === '/api/v1/settings/public-base-url'
      ? { public_base_url: value } : { export_mode: 'open' })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await vi.waitFor(() => expect(container.querySelector('[data-testid="live-link-unavailable"]')).not.toBeNull())
    expect(container.textContent).not.toContain('synthetic-leak')
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')!.value).toBe('')
    expect(container.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!.disabled).toBe(true)
  })

  it('retries a failed address read and copies all four public routes under the saved prefix', async () => {
    const base = 'https://public.example.test:8443/subscription'
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.assign(navigator, { clipboard: { writeText } })
    let offline = true
    vi.mocked(api.get).mockImplementation(async path => {
      if (path === '/api/v1/settings/auth') return { export_mode: 'open' }
      if (offline) throw new Error('Address read failed')
      return { public_base_url: `${base}/` }
    })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    expect(container.querySelector('[data-testid="live-link-unavailable"]')).toBeNull()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="live-link-unavailable"]')?.textContent).toContain('无法读取有效的对外访问地址'))
    const copy = container.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!
    expect(copy.disabled).toBe(true)
    expect(writeText).not.toHaveBeenCalled()
    offline = false
    container.querySelector<HTMLButtonElement>('[data-testid="live-link-unavailable"] button')!.click()
    await vi.waitFor(() => expect(copy.disabled).toBe(false))
    for (const { target, path } of clients) {
      await selectClient(target)
      expect(container.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!.value).toBe(`${base}${path}`)
      copy.click()
      await nextTick()
      expect(writeText).toHaveBeenLastCalledWith(`${base}${path}`)
    }
  })

  it('Download configuration button triggers download of correct target file via fetchBlob', async () => {
    const pub = usePublications()
    const appendSpy = vi.spyOn(document.body, 'appendChild')
    const originalClick = HTMLAnchorElement.prototype.click
    HTMLAnchorElement.prototype.click = vi.fn()

    const mockBlob = new Blob(['singbox-config-json'])
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      status: 200,
      headers: new Headers(),
      blob: async () => mockBlob,
      text: async () => 'singbox-config-json',
    } as any)

    try {
      const res = await pub.downloadDirectConfig('singbox', { mode: 'open' })
      expect(res).toBe(true)
      expect(fetchSpy).toHaveBeenCalledWith(
        expect.stringContaining('/singbox'),
        expect.objectContaining({ method: 'GET' })
      )
      expect(appendSpy).toHaveBeenCalled()

      const createdAnchor = appendSpy.mock.calls[0][0] as HTMLAnchorElement
      expect(createdAnchor.tagName).toBe('A')
      expect(createdAnchor.download).toBe('sing-box.json')
    } finally {
      HTMLAnchorElement.prototype.click = originalClick
      appendSpy.mockRestore()
    }
  })

  it('Compiler 422 error is not treated as a successful download and does not download error file', async () => {
    const pub = usePublications()
    const appendSpy = vi.spyOn(document.body, 'appendChild')

    vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: false,
      status: 422,
      headers: new Headers(),
      text: async () => JSON.stringify({
        error: {
          code: 'empty_group',
          message: 'Route group [Streaming] contains no reachable candidates',
        },
      }),
    } as any)

    await expect(pub.downloadDirectConfig('mihomo', { mode: 'open' })).rejects.toThrow(
      'Route group [Streaming] contains no reachable candidates'
    )

    // Essential contract: anchor must NEVER be created or clicked for 422 compiler error
    expect(appendSpy).not.toHaveBeenCalled()
  })

  it.each([
    {
      name: 'flat envelope',
      payload: { code: 'unsupported_target_capability', message: 'Unsupported transport', request_id: 'flat-request' },
      code: 'unsupported_target_capability', requestId: 'flat-request', message: 'Unsupported transport',
    },
    {
      name: 'nested envelope',
      payload: { error: { code: 'required_nonempty', message: 'Empty group', request_id: 'nested-request' } },
      code: 'required_nonempty', requestId: 'nested-request', message: 'Empty group',
    },
    {
      name: 'malformed message uses HTTP fallback',
      payload: { code: 'format_error', message: { token: 'do-not-render-object' } },
      code: 'format_error', requestId: 'header-request', message: 'HTTP 422',
    },
    {
      name: 'null envelope uses HTTP fallback',
      payload: null,
      code: 'download_compiler_error', requestId: 'header-request', message: 'HTTP 422',
    },
  ])('preserves direct download error identity: $name', async ({ payload, code, requestId, message }) => {
    const pub = usePublications()
    const appendSpy = vi.spyOn(document.body, 'appendChild')
    const blob = vi.fn()
    vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: false,
      status: 422,
      headers: new Headers({ 'X-Request-ID': 'header-request' }),
      text: async () => JSON.stringify(payload),
      blob,
    } as any)

    const err = await pub.downloadDirectConfig('surge', { mode: 'open' }).catch(error => error)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 422, code, requestId, message })
    expect(pub.downloadingTargets.value.surge).toBe(false)
    expect(appendSpy).not.toHaveBeenCalled()
    expect(blob).not.toHaveBeenCalled()
  })

  it('Redacts sensitive tokens from compiler download error messages without leaking secret', async () => {
    const pub = usePublications()

    vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: false,
      status: 422,
      headers: new Headers(),
      text: async () => 'Failed compilation for token=my-secret-credential-value in query',
    } as any)

    try {
      await pub.downloadDirectConfig('surge', { mode: 'open' })
      expect.fail('should have thrown error')
    } catch (err: any) {
      expect(err.message).not.toContain('my-secret-credential-value')
      expect(err.message).toContain('token=***')
    }
  })

  it('keeps all client links fail-closed while export mode is pending or failed, without changing server settings', async () => {
    let reject!: (error: Error) => void
    vi.mocked(api.get).mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail }))
    const put = vi.spyOn(api, 'put')
    const post = vi.spyOn(api, 'post')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.assign(navigator, { clipboard: { writeText } })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    for (const { target } of clients) {
      await selectClient(target)
      expect(container.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!.value).toBe('')
      const copy = container.querySelector<HTMLButtonElement>(`[data-testid-target="copy-client-subscription-${target}"]`)!
      expect(copy.disabled).toBe(true)
      copy.click()
    }
    reject(new Error('Export settings unavailable'))
    await Promise.resolve()
    await nextTick()
    await Promise.resolve()
    await nextTick()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="live-link-unavailable"]')?.textContent).toContain('Export settings unavailable'))
    for (const { target } of clients) {
      await selectClient(target)
      expect(container.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!.value).toBe('')
      expect(container.querySelector<HTMLButtonElement>(`[data-testid-target="copy-client-subscription-${target}"]`)!.disabled).toBe(true)
    }
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    const manual = container.querySelector<HTMLTextAreaElement>('[data-testid="manual-copy-textarea"]')!
    expect(manual.value).toBe('')
    expect(manual.closest<HTMLDialogElement>('dialog')!.open).toBe(false)
    expect(writeText).not.toHaveBeenCalled()
    container.querySelector<HTMLButtonElement>('[data-testid="live-link-unavailable"] button')!.click()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="live-link-unavailable"]')).toBeNull())
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-qx"]')!.value).toBe(`${location.origin}/qx`)
    expect(container.querySelector<HTMLButtonElement>('[data-testid-target="copy-client-subscription-qx"]')!.disabled).toBe(false)
    expect(put).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
  })

  it('PublicationsView disables downloads without a verified preview and never fetches a live export', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    const anchorClickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)

    await nextTick()

    const downloadBtn = container.querySelector('[data-testid="download-preview-btn"]')
    expect(downloadBtn).toBeNull()
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()

    await nextTick()

    expect(fetchSpy).not.toHaveBeenCalled()
    expect(anchorClickSpy).not.toHaveBeenCalled()
    expect(toastStore.items.value).toHaveLength(0)
  })

  it('Zero backend CRUD calls: completely eliminates /api/v1/subscription-links', async () => {
    const getSpy = vi.spyOn(api, 'get')
    const postSpy = vi.spyOn(api, 'post')

    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)

    await nextTick()

    expect(getSpy).not.toHaveBeenCalledWith('/api/v1/subscription-links')
    expect(postSpy).not.toHaveBeenCalledWith('/api/v1/subscription-links', expect.anything())
  })
})
