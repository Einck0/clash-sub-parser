// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { createApplication } from './app/bootstrap'
import { workspaces } from './app/navigation'

async function settle() { await new Promise(resolve => setTimeout(resolve, 0)); await nextTick() }
// JSDOM covers navigation and focus behavior, not CSS geometry. Layout acceptance
// is performed against the same-SHA image at 320/390/768/1024/1440 CSS pixels.
describe('active shell navigation across device modes', () => {
  let runtime: ReturnType<typeof createApplication> | undefined
  let host: HTMLDivElement
  let width: number
  let listeners: Set<EventListener>
  beforeEach(() => {
    localStorage.clear(); sessionStorage.clear(); width = 390; listeners = new Set()
    // JSDOM has no scrolling implementation. Retain observable router requests.
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    host = document.createElement('div'); document.body.append(host)
    vi.stubGlobal('matchMedia', (query: string) => ({
      media: query, get matches() { return query.includes('min-width') ? width >= 768 : false }, onchange: null,
      addEventListener: (_: string, listener: EventListener) => listeners.add(listener),
      removeEventListener: (_: string, listener: EventListener) => listeners.delete(listener),
      addListener: () => {}, removeListener: () => {}, dispatchEvent: () => true,
    }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('PointerEvent', MouseEvent)
  })
  afterEach(() => {
    runtime?.app.unmount(); host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals()
  })
  async function mount(path = '/nodes?q=retained') {
    runtime = createApplication({ history: createMemoryHistory(), locale: 'en-US', fetcher: vi.fn<typeof fetch>().mockImplementation(async path => new Response(JSON.stringify({ data: path === '/api/v1/auth/status' ? { mode: 'open', authenticated: true, subject: 'admin' } : path === '/api/v1/settings/auth' ? { export_mode: 'protected' } : path === '/api/v1/settings/public-base-url' ? { public_base_url: '' } : { items: [], total: 0 } }))) })
    await runtime.router.push(path); await runtime.router.isReady(); runtime.app.mount(host); await settle(); await settle()
  }
  function resize(next: number) { width = next; for (const listener of listeners) listener(new Event('change')) }
  it.each([false, true])('connects the actual navigation control to the shell without remounting or losing focus (storage denied=%s)', async denied => {
    if (denied) vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => { throw new Error('denied') })
    width = 1440; await mount('/settings/appearance?context=kept')
    const main = host.querySelector('main')!
    const control = host.querySelector<HTMLSelectElement>('[data-testid="navigation-preference"]')!
    expect(control.value).toBe('expanded'); expect(host.querySelector('.app-shell.is-compact')).toBeNull()
    control.focus(); control.value = 'compact'; control.dispatchEvent(new Event('change', { bubbles: true })); await nextTick()
    expect(runtime!.appearance.navigation.value).toBe('compact'); expect(host.querySelector('.app-shell.is-compact')).toBeTruthy()
    expect(host.querySelector('main')).toBe(main); expect(document.activeElement).toBe(control)
    expect(runtime!.router.currentRoute.value.fullPath).toBe('/settings/appearance?context=kept')
    if (!denied) expect(localStorage.getItem('csp.navigation')).toBe('compact')
    control.value = 'expanded'; control.dispatchEvent(new Event('change', { bubbles: true })); await nextTick()
    expect(runtime!.appearance.navigation.value).toBe('expanded'); expect(host.querySelector('.app-shell.is-compact')).toBeNull()
    expect(document.activeElement).toBe(control)
  })
  it('preserves an actual export input, route, and focus across navigation preference and viewport changes', async () => {
    width = 1440; await mount('/exports?context=kept')
    const input = host.querySelector<HTMLInputElement>('input[type="password"]')!
    input.value = 'synthetic-draft-secret'; input.dispatchEvent(new Event('input', { bubbles: true })); input.focus(); await nextTick()
    const main = host.querySelector('main')!
    runtime!.appearance.setNavigation('compact'); await nextTick()
    for (const next of [1024, 390, 1440]) {
      resize(next); await nextTick()
      expect(host.querySelector('main')).toBe(main); expect(host.querySelector('input[type="password"]')).toBe(input)
      expect(input.value).toBe('synthetic-draft-secret'); expect(document.activeElement).toBe(input)
      expect(runtime!.router.currentRoute.value.fullPath).toBe('/exports?context=kept')
    }
    expect(host.querySelector('.phase-notice')).toBeNull()
    expect(host.textContent).not.toContain('Framework preview')
  })
  it('keeps desktop/tablet routes as named native links and preserves same-page context and modified clicks', async () => {
    await mount()
    const sidebar = host.querySelector('.sidebar')!
    for (const item of workspaces) {
      const link = sidebar.querySelector<HTMLAnchorElement>(`a[aria-label="${runtime!.i18n.global.t(`nav.${item.id}`)}"]`)!
      expect(link).toBeTruthy()
      expect(link.getAttribute('title')).toBeTruthy()
      expect(link.getAttribute('href')).not.toContain('#')
    }
    const nodes = sidebar.querySelector<HTMLAnchorElement>('a[href="/nodes?q=retained"]')!
    nodes.click(); await settle()
    expect(runtime!.router.currentRoute.value.query.q).toBe('retained')
    const modified = new MouseEvent('click', { ctrlKey: true, bubbles: true, cancelable: true })
    let preventedByApplication: boolean | undefined
    // Observe after the RouterLink handler, then replace only the native document
    // navigation that JSDOM cannot perform. Do not hide application cancellation.
    const nativeNavigation = vi.fn((event: Event) => {
      preventedByApplication = event.defaultPrevented
      event.preventDefault()
    })
    document.addEventListener('click', nativeNavigation, { once: true })
    nodes.dispatchEvent(modified)
    expect(nativeNavigation).toHaveBeenCalledOnce()
    expect(preventedByApplication).toBe(false)
    expect(modified.defaultPrevented).toBe(true) // Only the browser-capability stub canceled it.
    expect(window.scrollTo).toHaveBeenCalled()
    host.querySelector<HTMLAnchorElement>('.skip-link')!.click()
    expect(document.activeElement).toBe(host.querySelector('main'))
  })
  it('opens a named Reka modal with every domain, closes on Escape and restores trigger focus', async () => {
    await mount('/chains')
    const more = host.querySelector<HTMLButtonElement>('[data-testid="framework-more"]')!
    more.focus(); more.click(); await settle(); await settle()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    expect(dialog).toBeTruthy()
    expect(dialog.getAttribute('aria-labelledby')).toBeTruthy()
    expect(dialog.getAttribute('aria-describedby')).toBeTruthy()
    await vi.waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true))
    for (const item of workspaces) expect(dialog.querySelector(`a[href="${item.path}"]`)).toBeTruthy()
    expect(dialog.querySelector('[aria-current="page"]')?.getAttribute('href')).toBe('/chains')
    document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await settle(); await settle()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    await vi.waitFor(() => expect(document.activeElement).toBe(more))
  })
  it('closes an open mobile overlay on tablet/desktop transition without replacing the page', async () => {
    await mount()
    const main = host.querySelector('main')!
    host.querySelector<HTMLButtonElement>('[data-testid="framework-more"]')!.click(); await settle()
    expect(document.querySelector('[role="dialog"]')).toBeTruthy()
    resize(1024); await settle(); await settle()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(host.querySelector('main')).toBe(main)
    expect(runtime!.router.currentRoute.value.query.q).toBe('retained')
    expect(document.body.style.pointerEvents).not.toBe('none')
    resize(1440); await settle()
    expect(host.querySelector('main')).toBe(main)
  })
  it('uses the same route after mobile More navigation and releases overlay effects on unmount', async () => {
    await mount()
    const dock = host.querySelector('[data-testid="framework-mobile-nav"]')!
    for (const route of ['nodes', 'sources', 'groups', 'exports']) expect(dock.querySelector(`a[href^="/${route}"]`)).toBeTruthy()
    host.querySelector<HTMLButtonElement>('[data-testid="framework-more"]')!.click(); await settle()
    document.querySelector<HTMLAnchorElement>('[role="dialog"] a[href="/dns"]')!.click()
    // RouterLink resolves the lazy DNS module before committing the new route.
    // Wait for that observable result, not a fixed number of event-loop turns.
    await vi.waitFor(() => {
      expect(runtime!.router.currentRoute.value.path).toBe('/dns')
      expect(host.querySelector('main h1')?.textContent).toBe(runtime!.i18n.global.t('nav.dns'))
      expect(host.querySelector('main .dns-toolbar')).toBeTruthy()
      expect(document.querySelector('[role="dialog"]')).toBeNull()
      expect(document.body.style.pointerEvents).not.toBe('none')
    })
    host.querySelector<HTMLButtonElement>('[data-testid="framework-more"]')!.click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeTruthy())
    runtime!.app.unmount(); runtime = undefined; await settle()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(document.body.style.pointerEvents).not.toBe('none')
    expect(listeners.size).toBe(0)
  })
})
