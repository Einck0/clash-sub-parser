// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { type Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn,zh as baseZh } from '../../shared/i18n/messages'
import { en,zh } from './messages'
import { en as probeEn,zh as probeZh } from '../probes/messages'
import NodesPage from './NodesPage.vue'
const fixture = (id: string) => ({ logical_id: id,display_name: `Synthetic ${id}`,protocol: 'ss',active: true,health_status: 'healthy',probe_eligibility: { eligible: true,reason: 'eligible' },capabilities: { speed: { verdict: 'available',throughput: 2048,observed_at: '2020-01-01T00:00:00Z',stale: false } } })
describe('formal inventory page', () => {
  let app: App; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup(); vi.restoreAllMocks() })
  it('mounts real server rows, synchronizes filters, keeps ID selection across pages and retains rows during pool updates', async () => {
    const get = vi.fn(async (path: string,options?: { params?: Record<string,unknown> }) => {
      if (path === '/api/v1/probes/pool') return { tasks: [],observed_at: '2026-12-06T00:00:00Z' }
      if (path === '/api/v1/probes/schedule') return { kinds: ['baseline'] }
      const page = Number(options?.params?.page ?? 1)
      return { items: [fixture(page === 1 ? 'first' : 'second')],total: 51,page,page_size: 50,summary: { all: 51,healthy: 50,unhealthy: 1,unknown: 0 } }
    })
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    const router = createRouter({ history: createMemoryHistory(),routes: [{ path: '/nodes',component: NodesPage,meta: { titleKey: 'nav.nodes' } }] }); await router.push('/nodes'); await router.isReady()
    app = createApp({ render: () => h(RouterView) }); app.provide(servicesKey,{ session,queryClient,api: { get,post: vi.fn(),put: vi.fn(),patch: vi.fn(),delete: vi.fn() } as unknown as Api })
    app.use(router); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,nodeDesk: en,probeDesk: probeEn },zh: { ...baseZh,nodeDesk: zh,probeDesk: probeZh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host)
    await vi.waitFor(() => { expect(host.querySelector('[data-node-id="first"]')).not.toBeNull(); expect(host.textContent).toContain('No worker tasks in the confirmed pool snapshot.') })
    const first = host.querySelector('[data-node-id="first"]')!
    expect(first.textContent).toContain('2048'); expect(first.textContent).toContain('Healthy')
    const select = first.querySelector('input')!; select.checked = true; select.dispatchEvent(new Event('change',{ bubbles: true })); await nextTick()
    const poolReads = get.mock.calls.filter(([path]) => path === '/api/v1/probes/pool').length
    await queryClient.invalidateQueries({ queryKey: ['probes','pool'] }); await nextTick()
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/pool')).toHaveLength(poolReads + 1)
    expect(host.querySelector('[data-node-id="first"]')).toBe(first)
    const next = [...host.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Next')!; next.click()
    // Route completion alone does not mean the new query and its DOM have settled.
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.page).toBe('2'); expect(host.textContent).toContain('Synthetic second'); expect(host.textContent).toContain('1 selected across pages')
      expect(host.querySelector('[data-node-id="second"]')).not.toBeNull(); expect(host.querySelector('[data-node-id="first"]')).toBeNull()
    })
    expect(get).toHaveBeenCalledWith('/api/v1/nodes',expect.objectContaining({ params: expect.objectContaining({ page: 2 }) }))
    expect(host.querySelector<HTMLInputElement>('[data-node-id="second"] input')!.checked).toBe(false)
    const search = host.querySelector('input[type="search"]')! as HTMLInputElement; search.value = 'filtered'; search.dispatchEvent(new Event('input',{ bubbles: true })); await nextTick()
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true }))
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.q).toBe('filtered'); expect(router.currentRoute.value.query.page).toBeUndefined()
      expect(get).toHaveBeenCalledWith('/api/v1/nodes',expect.objectContaining({ params: expect.objectContaining({ search: 'filtered',scope: 'enabled_subscriptions',page: 1 }) }))
      expect(host.querySelector('[data-node-id="first"]')).not.toBeNull()
    })
    expect(host.querySelector<HTMLInputElement>('[data-node-id="first"] input')!.checked).toBe(true)
  })
})
