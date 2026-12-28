// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { setLocale } from '@/locale'

const payload = (data: unknown, init: ResponseInit = {}) => new Response(JSON.stringify({ data }), {
  status: 200,
  headers: { 'content-type': 'application/json' },
  ...init,
})

async function mountDashboard(overrides: { health?: Response; nodes?: unknown; policyGroups?: Response } = {}) {
  setLocale('en-US')
  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), window.location.origin)
    const path = url.pathname
    if (path === '/healthz') return overrides.health ?? payload({ status: 'ok' })
    if (path === '/api/v1/nodes') return payload(overrides.nodes ?? {
      items: [{ logical_id: 'node-hk-01', display_name: 'Hong Kong 01', health_status: url.searchParams.get('health_status') ?? 'unknown' }], total: 1,
    })
    if (path === '/api/v1/subscriptions') return payload({ items: [], total: 0 })
    if (path === '/api/v1/policies/groups') return overrides.policyGroups ?? payload({ items: [], total: 0 })
    if (path === '/api/v1/policies/rules') return payload({ items: [], total: 0 })
    return payload({ items: [], total: 0 })
  })
  vi.stubGlobal('fetch', fetcher)
  const { default: DashboardView } = await import('./DashboardView.vue')
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/dashboard', name: 'dashboard', component: DashboardView },
      { path: '/nodes', name: 'nodes', component: { render: () => h('div', 'nodes') } },
      { path: '/nodes/:id', name: 'nodes-detail', component: { render: () => h('div', 'node detail') } },
      { path: '/subscriptions', name: 'subscriptions', component: { render: () => h('div', 'subscriptions') } },
      { path: '/subscriptions/:id', name: 'subscriptions-detail', component: { render: () => h('div', 'subscription detail') } },
      { path: '/publications', name: 'publications', component: { render: () => h('div', 'publications') } },
    ],
  })
  await router.push('/dashboard')
  await router.isReady()
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(DashboardView) })
  app.use(router)
  app.mount(host)
  await nextTick()
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
  return { app, host, router, fetcher }
}

describe('DashboardView real request states', () => {
  afterEach(() => {
    document.body.innerHTML = ''
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    setLocale('zh-CN')
  })

  it('distinguishes zero totals from unknown node health', async () => {
    const { app, host } = await mountDashboard()
    expect(host.textContent).toContain('0')
    expect(host.textContent?.toLowerCase()).toContain('unknown')
    app.unmount()
  })

  it('shows an unhealthy service conclusion after the health request fails', async () => {
    const { app, host } = await mountDashboard({ health: new Response('offline', { status: 503 }) })
    expect(host.querySelector('[role="status"]')?.textContent).toMatch(/failed|失败/)
    app.unmount()
  })

  it('navigates object links to the detail route and preserves the unhealthy list query', async () => {
    const { app, host, router } = await mountDashboard({
      nodes: { items: [{ logical_id: 'node-hk-01', display_name: 'Hong Kong 01', health_status: 'unhealthy' }], total: 1 },
    })
    const healthLink = host.querySelector<HTMLAnchorElement>('a[href*="health_status=unhealthy"]')
    expect(healthLink).toBeTruthy()
    healthLink!.click()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes'))
    expect(router.currentRoute.value.query.health_status).toBe('unhealthy')
    await router.push('/dashboard')
    await nextTick()
    const link = host.querySelector<HTMLAnchorElement>('a[href*="/nodes/node-hk-01"]')
    expect(link).toBeTruthy()
    link!.click()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes-detail'))
    expect(router.currentRoute.value.params.id).toBe('node-hk-01')
    app.unmount()
  })

  it('keeps node details and the Exports & links entry when a stats request fails, using only GET', async () => {
    const { app, host, fetcher } = await mountDashboard({
      policyGroups: payload({ error: { code: 'temporarily_unavailable' } }, { status: 503 }),
    })
    await vi.waitFor(() => {
      expect(host.querySelector('a[href*="/nodes/node-hk-01"]')).toBeTruthy()
      const exportsLink = [...host.querySelectorAll<HTMLAnchorElement>('a[href="/publications"]')]
        .find(link => link.textContent?.includes('Exports & links'))
      expect(exportsLink).toBeTruthy()
    })
    expect(fetcher.mock.calls.some(([input]) => String(input).startsWith('/api/v1/policies/groups'))).toBe(true)
    expect(fetcher.mock.calls.every(([, init]) => (init?.method ?? 'GET').toUpperCase() === 'GET')).toBe(true)
    app.unmount()
  })
})
