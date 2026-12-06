// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { createApplication } from './app/bootstrap'
import { workspaces } from './app/navigation'
import { en, zh } from './app/catalog'

const json = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
async function settle() { await new Promise(resolve => setTimeout(resolve, 0)); await nextTick() }

describe('active application: framework routes, providers and authentication', () => {
  let runtime: ReturnType<typeof createApplication> | undefined
  let host: HTMLDivElement
  let fetcher: ReturnType<typeof vi.fn<typeof fetch>>
  beforeEach(() => {
    localStorage.clear(); sessionStorage.clear()
    // JSDOM cannot scroll; observe the production router's scroll command instead.
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    host = document.createElement('div'); document.body.append(host)
    fetcher = vi.fn<typeof fetch>().mockImplementation(async input => {
      if (input === '/api/v1/auth/status') return json({ mode: 'open', authenticated: true, subject: 'admin' })
      if (String(input).startsWith('/api/v1/nodes?')) return json({ items: [], total: 12, page: 1, page_size: 50 })
      if (String(input).startsWith('/api/v1/subscriptions?')) return json({ items: [], total: 3, page: 1, page_size: 20 })
      if (input === '/healthz') return json({ status: 'ok' })
      if (input === '/readyz') return json({ ready: true })
      if (input === '/api/v1/settings/auth') return json({ admin_auth_enabled: true, export_auth_enabled: false, token_configured: false, admin_mode: 'open', export_mode: 'open' })
      if (input === '/api/v1/settings/public-base-url') return json({ public_base_url: '' })
      if (String(input).startsWith('/api/v1/policies/')) return json({ items: [], total: 0 })
      throw new Error(`Unexpected synthetic endpoint: ${input}`)
    })
  })
  afterEach(() => { runtime?.app.unmount(); host.remove(); document.cookie = 'csp_session=; Max-Age=0; Path=/'; vi.restoreAllMocks(); vi.unstubAllGlobals() })
  async function mount(path: string, locale: 'en-US' | 'zh-CN' = 'en-US') {
    runtime = createApplication({ history: createMemoryHistory(), fetcher, locale })
    await runtime.router.push(path); await runtime.router.isReady()
    runtime.app.mount(host); await settle(); await settle()
  }
  it('mounts all nine distinct domain pages using the actual bootstrap/provider chain', async () => {
    await mount('/nodes')
    expect(host.querySelector('h1')?.textContent).toBe(en.nav.nodes)
    expect(host.textContent).toContain('12')
    const descriptions = new Set<string>()
    for (const item of workspaces) {
      await runtime!.router.push(item.path); await settle()
      expect(host.querySelector('h1')?.textContent).toBe(en.nav[item.id])
      const page = host.querySelector('main > .workspace-page')!
      expect(page, `${item.id} mounts the actual workspace page`).toBeTruthy()
      expect(page.querySelector(':scope > .page-heading h1')?.textContent).toBe(en.nav[item.id])
      expect(page.querySelector(':scope > :not(.page-heading)'), `${item.id} renders domain content beyond its heading`).toBeTruthy()
      expect(page.querySelector('.phase-notice')).toBeNull()
      descriptions.add(page.querySelector('.page-heading p')!.textContent!)
      expect(host.querySelector('aside a[aria-current="page"]')?.getAttribute('href')).toBe(item.path)
    }
    expect(descriptions.size).toBe(9)
    expect(window.scrollTo).toHaveBeenCalled()
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true)
  })
  it('makes every settings section directly reachable and has working browser-only preferences', async () => {
    await mount('/settings/security')
    for (const section of ['connection', 'probes', 'filter', 'security', 'appearance']) {
      await runtime!.router.push(`/settings/${section}`); await settle()
      expect(host.querySelector('.section-nav a[aria-current="page"]')?.getAttribute('href')).toBe(`/settings/${section}`)
    }
    const controls = host.querySelectorAll<HTMLSelectElement>('.preference-controls select')
    controls[0]!.value = 'zh-CN'; controls[0]!.dispatchEvent(new Event('change', { bubbles: true })); await nextTick()
    expect(host.querySelector('h1')?.textContent).toBe(zh.nav.settings)
    expect(document.documentElement.lang).toBe('zh-CN')
    controls[1]!.value = 'dark'; controls[1]!.dispatchEvent(new Event('change', { bubbles: true })); await nextTick()
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(localStorage.getItem('csp.appearance')).toBe('dark')
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true) // Preferences never write server settings.
  })
  it('does not treat unknown routes or unknown settings sections as a business page', async () => {
    await mount('/settings/nonexistent')
    expect(host.querySelector('h1')?.textContent).toBe(en.app.notFound)
    host.querySelector<HTMLAnchorElement>('main a')!.click(); await settle()
    expect(runtime!.router.currentRoute.value.path).toBe('/nodes')
  })
  it('gates all private workspace reads until a real successful login, then clears cached data on logout', async () => {
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/auth/status') return json({ mode: 'protected', authenticated: false, subject: '' })
      if (path === '/api/v1/auth/login') {
        expect(JSON.parse(String(init?.body))).toEqual({ token: 'synthetic-admin' })
        return json({ mode: 'protected', authenticated: true, subject: 'admin', csrf_token: 'synthetic-csrf' })
      }
      if (path === '/api/v1/auth/logout') return json({ message: 'Logged out successfully' })
      if (String(path).startsWith('/api/v1/nodes?')) return json({ items: [], total: 7, page: 1, page_size: 50 })
      throw new Error('Unexpected fixture request')
    })
    await mount('/nodes')
    expect(host.querySelector('.app-shell')).toBeNull()
    expect(fetcher).toHaveBeenCalledTimes(1)
    const input = host.querySelector<HTMLInputElement>('input[type="password"]')!
    input.value = 'synthetic-admin'; input.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    host.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await settle(); await settle()
    expect(host.querySelector('h1')?.textContent).toBe(en.nav.nodes)
    expect(runtime!.queryClient.getQueryCache().getAll().length).toBeGreaterThan(0)
    host.querySelector<HTMLButtonElement>('[aria-label="Sign out"]')!.click(); await settle()
    expect(host.querySelector('.app-shell')).toBeNull()
    expect(runtime!.queryClient.getQueryCache().getAll()).toHaveLength(0)
    expect(host.textContent).not.toContain('synthetic-admin')
    expect(runtime!.session.failure.value).toBeNull()
    expect(host.textContent).not.toContain(en.auth.logoutUnconfirmed)
  })
  it.each(['en-US', 'zh-CN'] as const)('shows the actual four export targets and their output boundary in %s', async locale => {
    await mount('/exports', locale)
    const messages = locale === 'zh-CN' ? zh : en
    const targets = Array.from(host.querySelectorAll('.client-targets > div'))
    expect(targets.map(target => target.querySelector('dt')?.textContent)).toEqual(['Mihomo', 'sing-box', 'Surge', 'Quantumult X'])
    expect(targets[0]!.querySelector('dd')?.textContent).toContain(messages.exports.full)
    expect(targets[0]!.textContent).toContain(messages.exports.mihomoAlias)
    for (const target of targets.slice(1)) expect(target.querySelector('dd')?.textContent).toBe(messages.exports.nodesOnly)
    expect(host.querySelector('.boundary-note')?.textContent).toContain(messages.exports.boundaryNote)
    expect(host.textContent).not.toContain('V2Ray')
    expect(host.querySelector('aside a[aria-current="page"]')?.getAttribute('href')).toBe('/exports')
    expect(fetcher.mock.calls.some(([path]) => path === '/api/v1/settings/auth')).toBe(true)
    expect(fetcher.mock.calls.some(([path]) => path === '/api/v1/settings/public-base-url')).toBe(true)
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true) // No preview/publication before explicit action.
  })
  it('shows canonical draft recovery on the routed export page without automatically republishing the earlier ID', async () => {
    const original = fetcher.getMockImplementation()!
    let previews = 0
    const artifact = { target: 'mihomo', snapshot_digest: 'synthetic-snapshot-digest', content_digest: 'synthetic-content-digest', content: 'synthetic: configuration', content_type: 'text/plain', filename: 'synthetic.yaml', manifest: { node_count: 1, excluded_count: 0, excluded: [] } }
    fetcher.mockImplementation(async (path, init) => {
      if (path === '/api/v1/publications/preview') { previews++; return json({ ...artifact, snapshot_id: previews === 1 ? 'synthetic-original' : 'synthetic-new' }) }
      if (path === '/api/v1/publications') return new Response('truncated-success')
      if (path === '/api/v1/publications/synthetic-original') return json({ publication: { id: 'synthetic-original', target: 'mihomo', state: 'draft', snapshot_digest: artifact.snapshot_digest, content_digest: artifact.content_digest, created_at: '2026-01-01T00:00:00Z' } })
      return original(path, init)
    })
    await mount('/exports')
    const button = (label: string) => Array.from(host.querySelectorAll<HTMLButtonElement>('button')).find(item => item.textContent?.trim() === label)!
    button(en.exportDesk.preview).click(); await settle(); await settle()
    button(en.exportDesk.freeze).click(); await settle(); await settle()
    expect(host.textContent).toContain(en.exportDesk.draft)
    expect(host.textContent).toContain(en.exportDesk.draftObserved)
    expect(button(en.exportDesk.freeze).disabled).toBe(true)
    button(en.exportDesk.regenerateDraft).click(); await settle(); await settle()
    expect(host.textContent).toContain('synthetic-new'); expect(host.textContent).toContain('synthetic-original')
    expect(host.textContent).toContain(en.exportDesk.retainedAttempts)
    expect(button(en.exportDesk.freeze).disabled).toBe(false)
    expect(fetcher.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
  })
  it('does not enter a workspace when status rejects a stale bearer despite a valid-cookie fixture', async () => {
    document.cookie = 'csp_session=synthetic-valid-cookie; Path=/'
    sessionStorage.setItem('csp.admin.token', 'synthetic-stale-bearer')
    sessionStorage.setItem('csp.admin.csrf', 'synthetic-stale-csrf')
    fetcher.mockImplementation(async (path, init) => {
      expect(path).toBe('/api/v1/auth/status')
      expect(init?.credentials).toBe('same-origin')
      expect(document.cookie).toContain('csp_session=synthetic-valid-cookie')
      expect(new Headers(init?.headers).get('Authorization')).toBe('Bearer synthetic-stale-bearer')
      // Mirrors the server precedence regression: valid cookie cannot rescue an explicit invalid bearer.
      return json({ mode: 'protected', authenticated: false, subject: '' })
    })
    await mount('/exports') // Even a page without private reads must remain gated.
    expect(host.querySelector('.app-shell')).toBeNull()
    expect(host.querySelector('input[type="password"]')).toBeTruthy()
    expect(runtime!.session.canRead.value).toBe(false)
    expect(sessionStorage.getItem('csp.admin.token')).toBeNull()
    expect(sessionStorage.getItem('csp.admin.csrf')).toBeNull()
    expect(fetcher).toHaveBeenCalledTimes(1)
  })
  it.each([
    ['empty 200', () => new Response(null, { status: 200 })],
    ['204', () => new Response(null, { status: 204 })],
    ['arbitrary JSON', () => json({ unexpected: true })],
    ['wrong status', () => json({ status: 'healthy' })],
    ['null data', () => json(null)],
  ] as const)('does not confirm health from %s', async (_name, invalidResponse) => {
    const original = fetcher.getMockImplementation()!
    fetcher.mockImplementation((path, init) => path === '/healthz' ? Promise.resolve(invalidResponse()) : original(path, init))
    await mount('/overview')
    await vi.waitFor(() => expect(host.textContent).toContain(en.common.unavailable))
    expect(host.querySelector('.health-fact')).toBeNull()
    expect(host.textContent).not.toContain(en.overview.healthy)
  })
  it('retains a genuinely confirmed health fact with an explicit failed-refresh state after an invalid 2xx', async () => {
    await mount('/overview')
    await vi.waitFor(() => expect(host.querySelector('.health-fact')?.textContent).toBe(en.overview.healthy))
    const fact = host.querySelector('.health-fact')!
    fetcher.mockResolvedValue(json({ status: 'healthy' }))
    host.querySelector<HTMLButtonElement>('.summary-strip button')!.click()
    await vi.waitFor(() => expect(host.textContent).toContain(en.common.retained))
    expect(host.querySelector('.health-fact')).toBe(fact)
    expect(fact.closest('.query-region')?.textContent).not.toContain(en.common.current)
  })
  it.each([
    ['empty 200', () => new Response(null, { status: 200 })],
    ['204', () => new Response(null, { status: 204 })],
    ['arbitrary JSON', () => json({ unexpected: true })],
    ['wrong confirmation', () => json({ message: 'Not logged out' })],
    ['null data', () => json(null)],
  ] as const)('clears local credentials/cache immediately but reports unconfirmed server logout for %s', async (_name, invalidResponse) => {
    sessionStorage.setItem('csp.admin.token', 'synthetic-admin')
    sessionStorage.setItem('csp.admin.csrf', 'synthetic-csrf')
    let resolveLogout!: (response: Response) => void
    fetcher.mockImplementation(async path => {
      if (path === '/api/v1/auth/status') return json({ mode: 'protected', authenticated: true, subject: 'admin' })
      if (String(path).startsWith('/api/v1/nodes?')) return json({ items: [], total: 7, page: 1, page_size: 50 })
      if (path === '/api/v1/auth/logout') return new Promise<Response>(resolve => { resolveLogout = resolve })
      throw new Error('Unexpected fixture request')
    })
    await mount('/nodes')
    expect(runtime!.queryClient.getQueryCache().getAll().length).toBeGreaterThan(0)
    host.querySelector<HTMLButtonElement>('[aria-label="Sign out"]')!.click()
    expect(runtime!.session.canRead.value).toBe(false)
    expect(runtime!.queryClient.getQueryCache().getAll()).toHaveLength(0)
    expect(sessionStorage.getItem('csp.admin.token')).toBeNull()
    expect(sessionStorage.getItem('csp.admin.csrf')).toBeNull()
    resolveLogout(invalidResponse())
    await vi.waitFor(() => expect(host.textContent).toContain(en.auth.logoutUnconfirmed))
    expect(host.querySelector('.app-shell')).toBeNull()
    expect(runtime!.session.pending.value).toBe(false)
  })
  it('retries an unavailable overview total independently without replacing other confirmed facts or inventing zero', async () => {
    const original = fetcher.getMockImplementation()!
    let sourceReads = 0
    fetcher.mockImplementation(async (path, init) => {
      if (String(path).startsWith('/api/v1/subscriptions?')) { sourceReads++; return sourceReads === 1 ? json({}, 403) : json({ total: 8 }) }
      return original(path, init)
    })
    await mount('/overview')
    const metrics = host.querySelectorAll('.overview-metric')
    expect(metrics[0]!.querySelector('.metric-total')).toBeNull()
    expect(metrics[0]!.textContent).toContain(en.common.unavailable)
    const nodeTotal = metrics[1]!.querySelector('.metric-total')!
    expect(nodeTotal.textContent).toBe('12')
    const before = fetcher.mock.calls.length
    metrics[0]!.querySelector<HTMLButtonElement>('button')!.click(); await settle(); await settle()
    expect(metrics[0]!.querySelector('.metric-total')?.textContent).toBe('8')
    expect(metrics[1]!.querySelector('.metric-total')).toBe(nodeTotal)
    expect(fetcher.mock.calls.slice(before).every(([path]) => String(path).startsWith('/api/v1/subscriptions?'))).toBe(true)
    const totals = runtime!.queryClient.getQueryCache().getAll().filter(query => query.queryKey[1] === 'total').map(query => query.state.data)
    expect(totals.every(value => value && Object.keys(value as object).join(',') === 'total')).toBe(true)
  })
  it('preserves the last confirmed summary on refresh failure without remounting the page', async () => {
    await mount('/overview')
    const value = host.querySelector('.overview-metric .metric-total')!
    expect(value.textContent).toContain('3')
    fetcher.mockImplementation(async () => json({}, 403))
    host.querySelector<HTMLButtonElement>('.overview-metric button')!.click(); await settle(); await settle()
    expect(host.querySelector('.overview-metric .metric-total')).toBe(value)
    expect(value.textContent).toContain('3')
    expect(host.textContent).toContain(en.common.retained)
  })
})
