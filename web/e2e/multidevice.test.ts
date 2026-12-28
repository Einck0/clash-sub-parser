// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App as VueApp } from 'vue'
import App from '../src/App.vue'
import { credentials } from '../src/api/client'
import { locale, setLocale, setTheme, theme } from '../src/locale'
import { router, clearNavigation } from '../src/router'
import { session } from '../src/features/auth/session'
import type { NodeRow } from '../src/features/nodes/evidence'

interface FetchCall { url: string; init?: RequestInit }
type FetchHandler = (call: FetchCall) => Response | Promise<Response>

const sections = ['dashboard', 'subscriptions', 'nodes', 'probes', 'policy', 'rules', 'dns', 'chains', 'publications', 'settings']
let fetchMock: ReturnType<typeof vi.fn<typeof fetch>>
let handler: FetchHandler
const apps: Array<{ app: VueApp; host: HTMLElement }> = []

function response(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'test-request' },
  })
}

function node(overrides: Partial<NodeRow> = {}): NodeRow {
  return {
    logical_id: 'node-1',
    display_name: 'Node 001',
    protocol: 'ss',
    active: true,
    updated_at: '2026-01-01T00:00:00Z',
    health_status: 'healthy',
    probe_state: 'idle',
    probe_eligibility: { eligible: true, reason: 'eligible' },
    network_class: 'residential',
    capabilities: {
      baseline: { verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false },
      geo: { verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false, region: 'JP' },
    },
    target_compatibility: {},
    ...overrides,
  }
}

function page(items: NodeRow[], total = items.length, pageNumber = 1, pageSize = 25) {
  return {
    items,
    total,
    page: pageNumber,
    page_size: pageSize,
    summary: { healthy: 1, unhealthy: 0, unknown: 0, probing: 0, all: total },
  }
}

function defaultHandler(call: FetchCall) {
  const url = new URL(call.url, window.location.origin)
  if (url.pathname === '/api/v1/auth/status') return response({ mode: 'open', authenticated: true })
  if (url.pathname === '/healthz') return response({ status: 'ok' })
  if (url.pathname === '/api/v1/subscriptions' || url.pathname === '/api/v1/ip-risk/policies' ||
      url.pathname === '/api/v1/policies/groups' || url.pathname === '/api/v1/policies/rules') {
    return response({ items: [], total: 0, page: 1, page_size: 100 })
  }
  if (url.pathname === '/api/v1/nodes') return response(page([]))
  if (url.pathname === '/api/v1/probes/pool') {
    return response({ inventory_total: 0, candidate_total: 0, total_count: 0, probing_count: 0,
      queued_waiting_count: 0, healthy_count: 0, degraded_count: 0, unavailable_count: 0,
      untested_count: 0, undetermined_count: 0 })
  }
  if (url.pathname === '/api/v1/probes/runs') return response({ items: [], total: 0, page: 1, page_size: 100 })
  return response({})
}

async function mountApp(path = '/dashboard') {
  await router.push(path)
  await router.isReady()
  const host = document.createElement('div')
  host.id = 'test-app'
  document.body.append(host)
  const app = createApp(App).use(router)
  apps.push({ app, host })
  app.mount(host)
  await vi.waitFor(() => expect(host.querySelector('.rail')).not.toBeNull())
  return host
}

function resetSession() {
  credentials()
  session.mode = 'unknown'
  session.exportMode = 'unknown'
  session.authenticated = false
  session.phase = 'checking'
  session.busy = false
  session.expired = false
  session.failure = null
  session.generation = 0
}

function requestPath(call: FetchCall) {
  return new URL(call.url, window.location.origin).pathname
}

function nodeCalls() {
  return fetchMock.mock.calls
    .map(([url, init]) => ({ url: String(url), init }))
    .filter(call => requestPath(call) === '/api/v1/nodes')
}

function findButton(root: ParentNode, ...labels: string[]) {
  return [...root.querySelectorAll<HTMLButtonElement>('button')]
    .find(button => labels.some(label => button.textContent?.includes(label)))
}

beforeEach(() => {
  fetchMock = vi.fn<typeof fetch>(async (input, init) => handler({ url: String(input), init }))
  vi.stubGlobal('fetch', fetchMock)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  handler = defaultHandler
  localStorage.clear()
  sessionStorage.clear()
  setLocale('zh-CN')
  setTheme('light')
  resetSession()
})

afterEach(async () => {
  for (const { app, host } of apps.splice(0)) {
    app.unmount()
    host.remove()
  }
  document.body.innerHTML = ''
  await router.push('/dashboard')
  clearNavigation()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('real application shell and navigation', () => {
  it('mounts the authenticated App and exposes every desktop module as a real route link', async () => {
    const root = await mountApp()
    const links = [...root.querySelectorAll<HTMLAnchorElement>('.rail a')]
    expect(links.map(link => link.getAttribute('href'))).toEqual(sections.map(section => `#/${section}`))

    const visibleTitles: Record<string, string> = {
      dashboard: '概览', nodes: '节点',
    }
    for (const [path, title] of Object.entries(visibleTitles)) {
      await router.push(`/${path}`)
      await vi.waitFor(() => expect(root.querySelector('main h1')?.textContent).toContain(title))
    }

    expect([...root.querySelectorAll<HTMLAnchorElement>('.rail a')]).toHaveLength(sections.length)
  })

  it('opens, switches, and closes the mobile navigation without changing the page shell', async () => {
    const root = await mountApp('/dashboard')
    const menu = root.querySelector<HTMLButtonElement>('.menu-toggle')!
    menu.click()
    const dialog = await vi.waitFor(() => {
      const found = document.body.querySelector<HTMLElement>('[role="dialog"]')
      expect(found).not.toBeNull()
      return found!
    })
    expect(dialog.textContent).toContain('导航')

    const nodesLink = [...dialog.querySelectorAll<HTMLAnchorElement>('a')]
      .find(link => link.getAttribute('href') === '#/nodes')!
    nodesLink.click()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes'))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).toBeNull())
    expect(root.querySelector('main')).toBeTruthy()

    menu.click()
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).not.toBeNull())
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).toBeNull())
  })

  it('persists locale and theme preferences through the real header controls', async () => {
    const root = await mountApp()
    const localeButton = [...root.querySelectorAll<HTMLButtonElement>('.global-bar button')]
      .find(button => button.getAttribute('aria-label')?.includes('英语'))!
    const themeButton = root.querySelector<HTMLButtonElement>('button[aria-label="切换至暗色"]')!
    localeButton.click()
    themeButton.click()
    await vi.waitFor(() => expect(locale.value).toBe('en-US'))
    await vi.waitFor(() => expect(theme.value).toBe('dark'))
    expect(document.documentElement.lang).toBe('en-US')
    expect(root.querySelector('.rail a[href="#/publications"]')?.textContent?.trim()).toBe('Exports & links')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(localStorage.getItem('csp.ui.locale')).toBe('en-US')
    expect(localStorage.getItem('csp.ui.theme')).toBe('dark')

    setLocale('zh-CN')
    setTheme('light')
    expect(localStorage.getItem('csp.ui.locale')).toBe('zh-CN')
    expect(localStorage.getItem('csp.ui.theme')).toBe('light')
  })

  it('handles hash deep links, browser history, and unknown routes via the real router', async () => {
    handler = call => {
      const url = new URL(call.url, window.location.origin)
      if (url.pathname === '/api/v1/nodes' && url.searchParams.get('page') === '2') {
        return response(page([node({ logical_id: 'deep-page-2', display_name: 'Deep link page 2', health_status: 'unknown' })], 26, 2, 25))
      }
      return defaultHandler(call)
    }
    const root = await mountApp('/dashboard')
    await router.push('/nodes?health_status=unknown&page=2')
    await vi.waitFor(() => expect(root.textContent).toContain('Deep link page 2'))
    expect(window.location.hash).toContain('#/nodes?health_status=unknown&page=2')
    expect(router.currentRoute.value.query.health_status).toBe('unknown')
    expect(router.currentRoute.value.query.page).toBe('2')
    expect(nodeCalls().some(call => new URL(call.url, window.location.origin).searchParams.get('page') === '2')).toBe(true)

    await router.push('/dashboard')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('dashboard'))
    await router.back()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('nodes')
      expect(router.currentRoute.value.query.page).toBe('2')
    })
    await vi.waitFor(() => expect(root.textContent).toContain('Deep link page 2'))
    expect(router.currentRoute.value.query.health_status).toBe('unknown')
    await router.forward()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('dashboard'))
    await router.back()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('nodes')
      expect(router.currentRoute.value.query.page).toBe('2')
    })
    expect(root.querySelector('main')).toBeTruthy()

    await router.push('/not-a-real-module')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('dashboard'))
  })
})

describe('recoverable states, layers, and page errors', () => {
  it('keeps the authenticated shell while an empty page can recover by resetting filters', async () => {
    const root = await mountApp('/nodes?network_class=datacenter')
    expect(root.querySelector('main')).toBeTruthy()
    await vi.waitFor(() => expect(root.textContent).toContain('范围内没有匹配节点'))
    const reset = findButton(root, '重置筛选')
    expect(reset).toBeTruthy()
    const before = nodeCalls().length
    reset?.click()
    await vi.waitFor(() => expect(nodeCalls().length).toBeGreaterThan(before))
    const latest = new URL(nodeCalls().at(-1)!.url, window.location.origin)
    expect(latest.searchParams.has('network_class')).toBe(false)
    await vi.waitFor(() => expect(router.currentRoute.value.query.network_class).toBeUndefined())
    expect(root.querySelector('main')).toBeTruthy()
  })

  it('keeps the previous shell and presents a safe retry after a node network failure', async () => {
    let failed = true
    handler = call => {
      if (requestPath(call) === '/api/v1/nodes' && failed) {
        failed = false
        return Promise.reject(new TypeError('offline'))
      }
      return defaultHandler(call)
    }
    const root = await mountApp('/nodes')
    expect(root.querySelector('main')).toBeTruthy()
    await vi.waitFor(() => expect(root.textContent).toContain('无法连接服务'))
    const retry = findButton(root, '重试', 'Retry')
    expect(retry).toBeTruthy()
    retry?.click()
    await vi.waitFor(() => expect(root.textContent).not.toContain('无法连接服务'))
    expect(root.querySelector('main')).toBeTruthy()
  })

  it('traps focus in a real multi-select layer and closes only the top layer with Escape', async () => {
    const root = await mountApp('/nodes')
    const filter = findButton(root, '筛选', 'Filters')!
    filter.click()
    const filterDialog = await vi.waitFor(() => {
      const found = document.body.querySelector<HTMLElement>('[role="dialog"]')
      expect(found).not.toBeNull()
      return found!
    })
    const network = [...filterDialog.querySelectorAll<HTMLButtonElement>('button')]
      .find(button => button.textContent?.includes('出口网络类别'))!
    network.click()
    await vi.waitFor(() => expect(document.body.querySelectorAll('[role="dialog"]')).toHaveLength(2))
    expect(document.activeElement?.getAttribute('data-initial')).not.toBeNull()

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(document.body.querySelectorAll('[role="dialog"]')).toHaveLength(1))
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).toBeNull())
  })

  it('shows a recoverable page error when a route module fails to load', async () => {
    const root = await mountApp()
    let fail = true
    const path = '/broken-page-test'
    const remove = router.addRoute({
      path,
      component: () => fail ? Promise.reject(new Error('chunk failed')) : Promise.resolve({
        render: () => h('div', { class: 'recovered-page' }, 'Recovered page'),
      }),
    })
    try {
      await router.push(path).catch(() => undefined)
      await vi.waitFor(() => expect(root.querySelector('[role="alert"]')?.textContent).toContain('页面未能载入'))
      expect(root.querySelector('main')).toBeTruthy()
      fail = false
      findButton(root, '重试', 'Retry')?.click()
      await vi.waitFor(() => expect(root.querySelector('.recovered-page')).not.toBeNull())
      await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(path))
    } finally {
      remove()
      if (router.currentRoute.value.path === path) await router.push('/dashboard')
    }
  })
})

describe('nodes inventory interaction regression', () => {
  it('pages through the 250-node inventory, applies multi-select filters, and keeps route state', async () => {
    const all = Array.from({ length: 250 }, (_, index) => node({
      logical_id: `node-${index + 1}`,
      display_name: `Node ${String(index + 1).padStart(3, '0')}`,
      health_status: index === 249 ? 'unknown' : 'healthy',
      network_class: index % 2 ? 'datacenter' : 'residential',
      capabilities: index === 249 ? {
        baseline: { verdict: 'unknown', observed_at: '2026-01-01T00:00:00Z', stale: false },
        ai: { verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false },
      } : node().capabilities,
    }))
    handler = call => {
      const url = new URL(call.url, window.location.origin)
      if (url.pathname === '/api/v1/nodes') {
        const requestedPage = Number(url.searchParams.get('page') || 1)
        const size = Number(url.searchParams.get('page_size') || 25)
        const query = url.searchParams.get('search')?.toLowerCase() || ''
        const classes = url.searchParams.getAll('network_class')
        const filtered = all.filter(item => (!query || item.display_name.toLowerCase().includes(query)) &&
          (!classes.length || classes.includes(item.network_class)))
        const start = (requestedPage - 1) * size
        return response(page(filtered.slice(start, start + size), filtered.length, requestedPage, size))
      }
      return defaultHandler(call)
    }
    const root = await mountApp('/nodes')
    await vi.waitFor(() => expect(root.textContent).toContain('Node 001'))

    for (let pageNumber = 2; pageNumber <= 10; pageNumber += 1) {
      findButton(root, '下一页', 'Next')?.click()
      await vi.waitFor(() => expect(nodeCalls().some(call =>
        new URL(call.url, window.location.origin).searchParams.get('page') === String(pageNumber))).toBe(true))
      await vi.waitFor(() => expect(root.textContent).toContain(`Node ${String((pageNumber - 1) * 25 + 1).padStart(3, '0')}`))
    }
    expect(root.textContent).toContain('Node 250')

    const filter = findButton(root, '筛选', 'Filters')!
    filter.click()
    const filterDialog = await vi.waitFor(() => {
      const found = document.body.querySelector<HTMLElement>('[role="dialog"]')
      expect(found).not.toBeNull()
      return found!
    })
    const network = [...filterDialog.querySelectorAll<HTMLButtonElement>('button')]
      .find(button => button.textContent?.includes('出口网络类别'))!
    network.click()
    const networkDialog = await vi.waitFor(() => {
      const dialogs = document.body.querySelectorAll<HTMLElement>('[role="dialog"]')
      expect(dialogs).toHaveLength(2)
      return dialogs[1]!
    })
    const residential = [...networkDialog.querySelectorAll<HTMLLabelElement>('label')]
      .find(label => label.textContent?.includes('住宅'))!
    residential.querySelector<HTMLInputElement>('input')!.click()
    await nextTick()
    const datacenter = [...networkDialog.querySelectorAll<HTMLLabelElement>('label')]
      .find(label => label.textContent?.includes('机房'))!
    datacenter.querySelector<HTMLInputElement>('input')!.click()
    findButton(networkDialog, '完成', 'Done')?.click()
    await vi.waitFor(() => expect(document.body.querySelectorAll('[role="dialog"]')).toHaveLength(1))
    findButton(filterDialog, '完成', 'Done')?.click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.network_class).toEqual(['residential', 'datacenter']))
    await vi.waitFor(() => expect(nodeCalls().some(call => {
      const url = new URL(call.url, window.location.origin)
      return url.searchParams.getAll('network_class').join(',') === 'residential,datacenter' && url.searchParams.get('page') === '1'
    })).toBe(true))
    const filteredCall = nodeCalls().find(call => {
      const url = new URL(call.url, window.location.origin)
      return url.searchParams.getAll('network_class').join(',') === 'residential,datacenter' && url.searchParams.get('page') === '1'
    })!
    const filteredUrl = new URL(filteredCall.url, window.location.origin)
    expect(filteredUrl.searchParams.getAll('network_class')).toEqual(['residential', 'datacenter'])
    expect(filteredUrl.searchParams.get('page')).toBe('1')
  })

  it('rejects stale search responses and does not promote an AI-only observation to healthy', async () => {
    let releaseSlow: (() => void) | undefined
    let slowSignal: AbortSignal | undefined
    handler = call => {
      const url = new URL(call.url, window.location.origin)
      if (url.pathname !== '/api/v1/nodes') return defaultHandler(call)
      const search = url.searchParams.get('search')
      if (search === 'slow') {
        slowSignal = call.init?.signal ?? undefined
        return new Promise<Response>(resolve => { releaseSlow = () => resolve(response(page([node({ logical_id: 'slow', display_name: 'Slow result' })]))) })
      }
      if (search === 'latest') return response(page([node({ logical_id: 'latest', display_name: 'Latest result' })]))
      return response(page([node({ logical_id: 'baseline', display_name: 'Baseline result' })]))
    }
    const root = await mountApp('/nodes')
    const input = root.querySelector<HTMLInputElement>('input[type="search"]')!
    const form = input.closest('form')!
    input.value = 'slow'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(slowSignal).toBeDefined())
    input.value = 'latest'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.textContent).toContain('Latest result'))
    expect(slowSignal?.aborted).toBe(true)
    releaseSlow?.()
    await vi.waitFor(() => expect(root.textContent).not.toContain('Slow result'))
    expect(root.textContent).toContain('Latest result')

    const aiOnly = node({
      logical_id: 'ai-only', display_name: 'AI-only unknown', health_status: 'unknown',
      capabilities: {
        baseline: { verdict: 'unknown', observed_at: '2026-01-01T00:00:00Z', stale: false },
        ai: { verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false },
      },
    })
    handler = call => requestPath(call) === '/api/v1/nodes' ? response(page([aiOnly])) : defaultHandler(call)
    const aiSearch = root.querySelector<HTMLInputElement>('input[type="search"]')!
    const aiForm = aiSearch.closest('form')!
    aiSearch.value = 'ai-only'
    aiSearch.dispatchEvent(new Event('input', { bubbles: true }))
    aiForm.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.textContent).toContain('AI-only unknown'))
    const row = [...root.querySelectorAll<HTMLElement>('.ledger-row')]
      .find(element => element.textContent?.includes('AI-only unknown'))!
    expect(row.textContent).toContain('未知')
    expect(row.textContent).not.toContain('健康')
  })
})
