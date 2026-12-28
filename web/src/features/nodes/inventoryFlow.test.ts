// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter, RouterView, type Router } from 'vue-router'
import { api } from '@/api/client'
import { locale } from '@/locale'
import NodesView from './NodesView.vue'
import type { NodeRow } from './evidence'

function node(id: string, changes: Partial<NodeRow> = {}): NodeRow {
  return {
    logical_id: id, display_name: `Node ${id}`, protocol: 'ss', active: true,
    updated_at: '2026-01-01T00:00:00Z', health_status: 'healthy', probe_state: 'idle',
    probe_eligibility: { eligible: true, reason: 'eligible' }, network_class: 'residential',
    target_compatibility: {}, ...changes,
  }
}
const rows = Array.from({ length: 100 }, (_, i) => node(`n${i}`))
const sourcePage = { items: [], total: 0, page: 1, page_size: 100 }
let app: App | undefined
let host: HTMLElement = document.createElement('main')
let router: Router
let originalLocale: typeof locale.value

function button(label: string, root: ParentNode = document.body) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(el => el.textContent?.trim().includes(label))
  if (!found) throw new Error(`Missing button: ${label}`)
  return found
}
function dialog() {
  const found = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].at(-1)
  if (!found) throw new Error('Missing dialog')
  return found
}
async function click(element: HTMLElement) {
  element.click()
  await nextTick()
}
async function mount(path: string) {
  host = document.createElement('main')
  host.tabIndex = -1
  document.body.appendChild(host)
  router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/nodes', name: 'nodes', component: NodesView },
    { path: '/nodes/:id', name: 'nodes-detail', component: NodesView },
    { path: '/nodes/:id/:action', name: 'nodes-action', component: NodesView },
  ] })
  await router.push(path)
  await router.isReady()
  app = createApp({ render: () => h(RouterView, { key: router.currentRoute.value.path }) })
  app.use(router)
  app.mount(host)
  await nextTick()
}
type ReadOptions = { listRows?: NodeRow[]; observations?: (id: string) => unknown }
function setupReads(detail: () => NodeRow = () => rows[0], schedule: () => { kinds: string[] } = () => ({ kinds: ['baseline', 'geo'] }), readOptions: ReadOptions = {}) {
  return vi.spyOn(api, 'get').mockImplementation(async (path, request) => {
    if (path === '/api/v1/subscriptions' || path === '/api/v1/ip-risk/policies') return sourcePage as never
    if (path === '/api/v1/probes/schedule') return schedule() as never
    if (path === '/api/v1/nodes') {
      const page = Number(request?.params?.page ?? 1)
      const size = Number(request?.params?.page_size ?? 25)
      const items = readOptions.listRows ?? rows
      return { items: items.slice((page - 1) * size, page * size).map(item => ({ ...item })), total: items.length, page, page_size: size,
        summary: { healthy: items.length, unhealthy: 0, unknown: 0, probing: 0, all: items.length } } as never
    }
    if (path === '/api/v1/nodes/n0') return { node: detail() } as never
    if (path === '/api/v1/nodes/n0/source-history') return { current_sources: [], history: [], attribution_status: 'complete' } as never
    const match = path.match(/^\/api\/v1\/nodes\/([^/]+)\/observations$/)
    if (match) return (await readOptions.observations?.(decodeURIComponent(match[1])) ?? { items: [], total: 0, page: 1, page_size: request?.params?.page_size }) as never
    throw Error(`Unexpected API read: ${path}`)
  })
}

beforeEach(() => {
  originalLocale = locale.value
  locale.value = 'zh-CN'
  vi.stubGlobal('innerWidth', 375)
  vi.useFakeTimers()
  vi.spyOn(api, 'post').mockRejectedValue(new Error('Unexpected API write'))
})

afterEach(() => {
  app?.unmount()
  app = undefined
  vi.clearAllTimers()
  vi.useRealTimers()
  host?.remove()
  locale.value = originalLocale
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('node inventory interactions', () => {
  it('loads history only for the focused row with the bounded encoded request and keeps selection independent', async () => {
    const get = setupReads(undefined, undefined, {
      listRows: [node('n0', { connection_revision: 3, capabilities: { baseline: { verdict: 'available', observed_at: '2026-01-02T00:00:00Z', stale: false, latency_ms: 42 } } }), ...rows.slice(1).map(row => ({ ...row, connection_revision: 1 }))],
      observations: id => id === 'n0' ? { items: [{ id: 'o1', node_logical_id: 'n0', probe_run_id: 'r1', kind: 'baseline', verdict: 'available', observed_at: '2026-01-01T00:00:00Z', latency_ms: 51, redacted_summary: '', connection_revision: 3 }], total: 1, page: 1, page_size: 24 } : { items: [], total: 0, page: 1, page_size: 24 },
    })
    const post = vi.mocked(api.post)
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await vi.waitFor(() => expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0/observations')).toHaveLength(1))
    const request = get.mock.calls.find(call => call[0] === '/api/v1/nodes/n0/observations')!
    expect(request[1]?.params).toMatchObject({ page: 1, page_size: 24 })
    expect(host.querySelector('[data-anchor="n0"]')?.classList.contains('is-current')).toBe(true)
    const trend = [...host.querySelectorAll<HTMLButtonElement>('[data-anchor="n0"] button')].find(el => /查看中|查看趋势/.test(el.textContent ?? ''))!
    expect(trend.getAttribute('aria-pressed')).toBe('true')
    expect(trend.textContent).toContain('查看中')
    expect(host.querySelector('.telemetry .current-latency')?.textContent).toContain('42')
    await vi.waitFor(() => expect(host.querySelector('.telemetry .history')?.textContent).toContain('51 ms'))
    expect(host.querySelectorAll('.history circle')).toHaveLength(1)
    expect(host.querySelector('.history path')).toBeNull()
    expect(host.querySelectorAll('[data-anchor]')).toHaveLength(25)
    expect(post).not.toHaveBeenCalled()

    await click(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input[type="checkbox"]')!)
    expect(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input[type="checkbox"]')!.checked).toBe(true)
    await vi.advanceTimersByTimeAsync(10000)
    expect(get.mock.calls.filter(call => call[0].endsWith('/observations'))).toHaveLength(1)
  })

  it('does not let a late observation response replace the newly focused row', async () => {
    let resolveOld: ((value: unknown) => void) | undefined
    const get = setupReads(undefined, undefined, {
      listRows: [node('n0', { connection_revision: 4 }), node('n1', { connection_revision: 1 })],
      observations: id => id === 'n0' ? new Promise(resolve => { resolveOld = resolve }) : { items: [{ id: 'new', node_logical_id: 'n1', probe_run_id: 'r', kind: 'baseline', verdict: 'available', observed_at: '2026-01-02T00:00:00Z', latency_ms: 73, redacted_summary: '', connection_revision: 1 }], total: 1, page: 1, page_size: 24 },
    })
    const post = vi.mocked(api.post)
    await mount('/nodes')
    await vi.waitFor(() => expect(resolveOld).toBeDefined())
    const second = host.querySelector('[data-anchor="n1"]')!
    const trend = [...second.querySelectorAll<HTMLButtonElement>('button')].find(el => /查看趋势/.test(el.textContent ?? ''))!
    await click(trend)
    await vi.waitFor(() => expect(host.querySelector('.telemetry .history')?.textContent).toContain('73'))
    resolveOld?.({ items: [{ id: 'old', node_logical_id: 'n0', probe_run_id: 'r', kind: 'baseline', verdict: 'available', observed_at: '2026-01-01T00:00:00Z', latency_ms: 11, redacted_summary: '', connection_revision: 4 }], total: 1, page: 1, page_size: 24 })
    await vi.advanceTimersByTimeAsync(0)
    expect(host.querySelector('.telemetry .history')?.textContent).toContain('73 ms')
    expect(host.querySelector('.telemetry .history')?.textContent).not.toContain('11 ms')
    expect(host.querySelector('[data-anchor="n1"]')?.classList.contains('is-current')).toBe(true)
    expect(post).not.toHaveBeenCalled()
    expect(get.mock.calls.filter(call => /\/observations$/.test(call[0])).map(call => call[0])).toEqual([
      '/api/v1/nodes/n0/observations', '/api/v1/nodes/n1/observations',
    ])
  })

  it('restores repeated route filters, page two at size 50, bare-path clear, and back/forward on one list instance', async () => {
    const get = setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const calls = () => get.mock.calls.filter(call => call[0] === '/api/v1/nodes')
    const firstCount = calls().length

    await router.push({ name: 'nodes', query: { protocol: ['ss', 'trojan'], network_class: ['residential', 'mobile'], page: '2', page_size: '50' } })
    await vi.waitFor(() => expect(router.currentRoute.value.query.protocol).toEqual(['ss', 'trojan']))
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n50"]')).not.toBeNull())
    expect(router.currentRoute.value.query.page).toBe('2')
    expect(router.currentRoute.value.query.page_size).toBe('50')
    expect(host.querySelector('[data-anchor="n0"]')).toBeNull()
    expect(calls()).toHaveLength(firstCount + 1)
    expect(calls().at(-1)?.[1]?.params).toMatchObject({
      protocol: ['ss', 'trojan'], network_class: ['residential', 'mobile'], page: 2, page_size: 50,
    })

    await router.push({ name: 'nodes' })
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    expect(router.currentRoute.value.fullPath).toBe('/nodes')
    expect(calls()).toHaveLength(firstCount + 2)

    await router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.query.page).toBe('2'))
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n50"]')).not.toBeNull())
    expect(router.currentRoute.value.query.protocol).toEqual(['ss', 'trojan'])
    expect(calls()).toHaveLength(firstCount + 3)
  })

  it('preserves page selection, keyed DOM and focus on repeated reads, then restores filters and selection after detail navigation', async () => {
    const get = setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelectorAll('[data-anchor]')).toHaveLength(25))

    await click(host.querySelector<HTMLButtonElement>('.filter-toggle')!)
    await click(button('协议', dialog()))
    for (const name of ['ss', 'trojan']) {
      const option = [...dialog().querySelectorAll('label')].find(el => el.textContent?.trim() === name)
      expect(option).toBeDefined()
      await click(option!.querySelector<HTMLInputElement>('input')!)
    }
    await click(button('完成', dialog()))
    await click(button('完成', dialog()))
    await vi.waitFor(() => expect(router.currentRoute.value.query.protocol).toEqual(['ss', 'trojan']))
    await vi.waitFor(() => expect(host.querySelectorAll('[data-anchor]')).toHaveLength(25))

    const selectPage = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')]
      .find(input => input.parentElement?.textContent?.includes('本页可探测'))!
    await click(selectPage)
    await vi.waitFor(() => expect(button('探测所选', host).textContent).toContain('(25)'))
    await vi.waitFor(() => expect(router.currentRoute.value.query.selection).toBeTruthy())
    const firstSelection = router.currentRoute.value.query.selection
    const size = host.querySelector<HTMLSelectElement>('select[aria-label="每页条数"]')!
    size.value = '100'
    size.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.page_size).toBe('100'))
    await vi.waitFor(() => expect(host.querySelectorAll('[data-anchor]')).toHaveLength(100))
    expect(router.currentRoute.value.query.selection).toBe(firstSelection)
    expect(button('探测所选', host).textContent).toContain('(25)')
    expect(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input')!.checked).toBe(true)
    expect(host.querySelector<HTMLInputElement>('[data-anchor="n25"] input')!.checked).toBe(false)
    const all100 = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')]
      .find(input => input.parentElement?.textContent?.includes('本页可探测'))!
    await click(all100)
    await vi.waitFor(() => expect(button('探测所选', host).textContent).toContain('(100)'))
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.selection).toBeTruthy()
      expect(router.currentRoute.value.query.selection).not.toBe(firstSelection)
    })
    const allSelection = router.currentRoute.value.query.selection

    const firstRow = host.querySelector<HTMLElement>('[data-anchor="n0"]')!
    const link = firstRow.querySelector<HTMLAnchorElement>('a')!
    link.focus()
    const before = get.mock.calls.filter(call => call[0] === '/api/v1/nodes').length
    await click(button('刷新', host))
    await vi.waitFor(() => expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes').length).toBeGreaterThan(before))
    await vi.waitFor(() => expect(button('刷新', host).disabled).toBe(false))
    await vi.waitFor(() => expect(router.currentRoute.value.query.selection).toBe(allSelection))
    expect(host.querySelector('[data-anchor="n0"]')).toBe(firstRow)
    expect(document.activeElement).toBe(link)
    expect(firstRow.querySelector<HTMLInputElement>('input')!.checked).toBe(true)

    await click(link)
    await vi.waitFor(() => expect(host.textContent).toContain('当前观测'))
    expect(router.currentRoute.value.name).toBe('nodes-detail')
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes'))
    await vi.waitFor(() => expect(host.querySelectorAll('[data-anchor]')).toHaveLength(100))
    expect(router.currentRoute.value.query.protocol).toEqual(['ss', 'trojan'])
    expect(router.currentRoute.value.query.page_size).toBe('100')
    await vi.waitFor(() => expect(router.currentRoute.value.query.selection).toBe(allSelection))
    expect(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input')!.checked).toBe(true)
    expect(host.querySelector<HTMLInputElement>('[data-anchor="n25"] input')!.checked).toBe(true)
    expect(button('探测所选', host).textContent).toContain('(100)')
  })

  it('clears a pending range selection and aborts its collection when the query changes', async () => {
    let resolveRange: ((value: unknown) => void) | undefined
    const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/subscriptions' || path === '/api/v1/ip-risk/policies') return sourcePage as never
      if (path === '/api/v1/nodes') {
        const params = options?.params ?? {}
        if (Number(params.page_size) === 100) return new Promise(resolve => { resolveRange = resolve }) as never
        const page = Number(params.page ?? 1)
        const size = Number(params.page_size ?? 25)
        return { items: rows.slice((page - 1) * size, page * size).map(item => ({ ...item })), total: rows.length, page, page_size: size, summary: { healthy: rows.length, unhealthy: 0, unknown: 0, probing: 0, all: rows.length } } as never
      }
      if (path === '/api/v1/nodes/n0') return { node: rows[0] } as never
      if (path === '/api/v1/nodes/n0/source-history') return { current_sources: [], history: [], attribution_status: 'complete' } as never
      if (path === '/api/v1/nodes/n0/observations') return { items: [], total: 0, page: 1, page_size: 10 } as never
      throw Error(`Unexpected API read: ${path}`)
    })
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await click(button('选中全部匹配中的可探测节点', host))
    await vi.waitFor(() => expect(button('核对中', host)).toBeTruthy())
    const before = get.mock.calls.at(-1)?.[1]?.signal as AbortSignal
    expect(before.aborted).toBe(false)

    await router.push({ name: 'nodes', query: { protocol: ['trojan'] } })
    await vi.waitFor(() => expect(before.aborted).toBe(true))
    expect(button('选中全部匹配中的可探测节点', host)).toBeTruthy()
    resolveRange?.({ items: rows, total: rows.length, page: 1, page_size: 100 })
    await nextTick()
    expect(button('探测所选', host).textContent).not.toContain('(100)')
  })

  it('closes the old launch dialog when its query scope changes and never submits that plan', async () => {
    const post = vi.mocked(api.post)
    setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await click(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input')!)
    await click(button('探测所选', host))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).not.toBeNull())

    await router.push({ name: 'nodes', query: { protocol: ['trojan'] } })
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).toBeNull())
    expect(router.currentRoute.value.query.protocol).toEqual(['trojan'])
    expect(post).not.toHaveBeenCalled()
  })

  it('rechecks eligibility before submitting and blocks a changed node', async () => {
    const post = vi.mocked(api.post)
    const get = setupReads(() => node('n0', { probe_eligibility: { eligible: false, reason: 'inactive' } }))
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await click(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input')!)
    await click(button('探测所选', host))
    await vi.waitFor(() => expect(button('确认提交', dialog()).disabled).toBe(false))
    await click(button('确认提交', dialog()))
    await vi.waitFor(() => expect(dialog().textContent).toContain('范围或资格已变化，未提交'))
    expect(get.mock.calls.some(call => call[0] === '/api/v1/nodes/n0')).toBe(true)
    expect(post).not.toHaveBeenCalled()
  })

  const scheduleCases: [string, () => { kinds: string[] }, boolean][] = [
    ['schedule read failure then retry', (() => {
      let calls = 0
      return () => {
        calls++
        if (calls === 1) throw Error('schedule unavailable')
        return { kinds: ['baseline', 'geo'] }
      }
    })(), true],
    ['invalid saved kinds', () => ({ kinds: ['not-a-probe-kind'] }), false],
  ]
  it.each(scheduleCases)('%s never posts before a valid saved schedule and exposes retry', async (_label, schedule, recovers) => {
    const post = vi.mocked(api.post)
    const get = setupReads(() => rows[0], schedule)
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await click(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input')!)
    await click(button('探测所选', host))
    await vi.waitFor(() => expect(document.body.querySelector('[role="dialog"]')).not.toBeNull())
    await vi.waitFor(() => expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('无法读取已保存的检测项目'))
    expect(button('确认提交', dialog()).disabled).toBe(true)
    expect(post).not.toHaveBeenCalled()

    await click(button('重试', dialog()))
    if (recovers) {
      await vi.waitFor(() => expect(button('确认提交', dialog()).disabled).toBe(false))
    } else {
      await vi.waitFor(() => expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('无法读取已保存的检测项目'))
      expect(button('确认提交', dialog()).disabled).toBe(true)
    }
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/probes/schedule').length).toBeGreaterThan(1)
    expect(post).not.toHaveBeenCalled()
  })
  it('renders a fresh failed speed as failure and labels the previous sample as historical', async () => {
    setupReads(() => node('n0', { capabilities: { speed: {
      verdict: 'error', observed_at: '2026-01-02T00:00:00Z', stale: false, throughput: 999,
      previous_speed: { throughput: 321, observed_at: '2026-01-01T00:00:00Z', connection_revision: 1 },
    } } }))
    await mount('/nodes/n0')
    await vi.waitFor(() => expect(host.textContent).toContain('当前观测'))
    const measurement = [...host.querySelectorAll<HTMLElement>('.measure')].find(el => el.querySelector('strong')?.textContent === '测速')!
    expect(measurement.textContent).toContain('检测失败')
    expect(measurement.textContent).not.toContain('999 KiB/s')
    expect(measurement.textContent).toContain('仅历史测速 · 321 KiB/s')
  })
})
