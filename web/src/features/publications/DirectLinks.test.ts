// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api } from '@/api/client'
import DirectLinks from './DirectLinks.vue'

const settle = async () => {
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
}

describe('DirectLinks', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp>
  let originalClipboard: PropertyDescriptor | undefined
  const writeText = vi.fn().mockResolvedValue(undefined)

  beforeEach(() => {
    vi.restoreAllMocks()
    writeText.mockClear()
    originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    root = document.createElement('div')
    document.body.append(root)
    app = createApp({ render: () => h(DirectLinks) })
  })

  afterEach(() => {
    app.unmount()
    root.remove()
    if (originalClipboard) Object.defineProperty(navigator, 'clipboard', originalClipboard)
    else Reflect.deleteProperty(navigator, 'clipboard')
    vi.restoreAllMocks()
  })

  it('copies credential-free direct URLs for all four selected targets, retaining the base prefix', async () => {
    const fixtureToken = 'fixture-secret-token-do-not-copy'
    const base = `${window.location.origin}/proxy-prefix`
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/settings/auth') return { token_configured: true, export_mode: 'protected', export_auth_enabled: true }
      if (path === '/api/v1/settings/public-base-url') return { public_base_url: base }
      throw new Error(`unexpected GET ${path}`)
    })

    app.mount(root)
    await settle()
    expect(get).toHaveBeenCalledWith('/api/v1/settings/auth', { signal: expect.any(AbortSignal) })
    expect(get).toHaveBeenCalledWith('/api/v1/settings/public-base-url', { signal: expect.any(AbortSignal) })
    const select = root.querySelector<HTMLSelectElement>('select')!
    const copy = root.querySelector<HTMLButtonElement>('button[data-copy-direct]')!
    const address = root.querySelector<HTMLInputElement>('input[readonly]')!
    expect(select).not.toBeNull()
    expect(copy).not.toBeNull()
    expect(address).not.toBeNull()

    for (const target of ['mihomo', 'singbox', 'surge', 'qx']) {
      select.value = target
      select.dispatchEvent(new Event('change', { bubbles: true }))
      await nextTick()
      expect(address.value).toBe(`${base}/${target}`)
      expect(copy.disabled).toBe(false)
      copy.click()
      await settle()
      expect(writeText).toHaveBeenLastCalledWith(`${base}/${target}`)
    }
    expect(writeText).toHaveBeenCalledTimes(4)
    expect(root.textContent).not.toContain(fixtureToken)
    expect(root.innerHTML).not.toContain(fixtureToken)
    expect(address.value).not.toContain(fixtureToken)
    for (const [value] of writeText.mock.calls) {
      expect(value).not.toContain(fixtureToken)
      expect(value).not.toMatch(/[?&](token|authorization)=/i)
    }
  })

  it('disables copying when export is protected and no system token is configured', async () => {
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/settings/auth') return { token_configured: false, export_mode: 'protected', export_auth_enabled: true }
      if (path === '/api/v1/settings/public-base-url') return { public_base_url: `${window.location.origin}/proxy-prefix` }
      throw new Error(`unexpected GET ${path}`)
    })

    app.mount(root)
    await settle()
    const copy = root.querySelector<HTMLButtonElement>('button[data-copy-direct]')!
    const address = root.querySelector<HTMLInputElement>('input[readonly]')!
    expect(copy.disabled).toBe(true)
    expect(address.value).toBe('')
    copy.click()
    await settle()
    expect(writeText).not.toHaveBeenCalled()
  })

  it('permits a credential-free direct URL when export is explicitly open without a configured token', async () => {
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/settings/auth') return { token_configured: false, export_mode: 'open', export_auth_enabled: false }
      if (path === '/api/v1/settings/public-base-url') return { public_base_url: `${window.location.origin}/prefix` }
      throw new Error(`unexpected GET ${path}`)
    })

    app.mount(root)
    await settle()
    const copy = root.querySelector<HTMLButtonElement>('button[data-copy-direct]')!
    expect(copy.disabled).toBe(false)
    copy.click()
    await settle()
    expect(writeText).toHaveBeenCalledOnce()
    expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/prefix/mihomo`)
  })
})
