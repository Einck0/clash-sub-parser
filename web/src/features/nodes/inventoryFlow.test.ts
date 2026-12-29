// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter, RouterView, type Router } from 'vue-router'
import { api, ApiError } from '@/api/client'
import { locale } from '@/locale'
import NodesView from './NodesView.vue'
import LaunchRun from './LaunchRun.vue'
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
const sourcePage = { items: [{ id: 'sub-a', name: 'Primary source', enabled: true }], total: 1, page: 1, page_size: 100 }
const policyPage = { items: [], total: 0, page: 1, page_size: 100 }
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
async function saveConnection() {
  await nextTick()
  const save = button('保存连接', host)
  expect(save.disabled).toBe(false)
  await click(save)
}
async function mount(path: string) {
  host = document.createElement('main')
  host.tabIndex = -1
  document.body.appendChild(host)
  router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/nodes', name: 'nodes', component: NodesView },
    { path: '/nodes/:id', name: 'nodes-detail', component: NodesView },
    { path: '/nodes/:id/:action', name: 'nodes-action', component: NodesView },
    { path: '/probes', name: 'probes', component: { template: '<div />' } },
    { path: '/probes/:id', name: 'probes-detail', component: { template: '<div />' } },
  ] })
  await router.push(path)
  await router.isReady()
  app = createApp({ render: () => h(RouterView, { key: router.currentRoute.value.path }) })
  app.use(router)
  app.mount(host)
  await nextTick()
}
type ReadOptions = { listRows?: NodeRow[]; observations?: (id: string) => unknown }
async function mountLaunch(props: {ids:string[]; speed?:boolean; targetName?:string}) {
  host = document.createElement('main')
  document.body.appendChild(host)
  router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/launch', name: 'launch', component: { template: '<div />' } },
    { path: '/probes', name: 'probes', component: { template: '<div />' } },
    { path: '/probes/:id', name: 'probes-detail', component: { template: '<div />' } },
  ] })
  await router.push('/launch')
  await router.isReady()
  app = createApp({ render: () => h(LaunchRun, props) })
  app.use(router)
  app.mount(host)
  await nextTick()
}
function setupReads(detail: () => NodeRow = () => rows[0], schedule: () => { kinds: string[] } = () => ({ kinds: ['baseline', 'geo'] }), readOptions: ReadOptions = {}) {
  return vi.spyOn(api, 'get').mockImplementation(async (path, request) => {
    if (path === '/api/v1/subscriptions') return sourcePage as never
    if (path === '/api/v1/ip-risk/policies') return policyPage as never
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
    expect(host.querySelectorAll('.ledger-row[data-anchor]')).toHaveLength(25)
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
    await vi.waitFor(() => expect(host.querySelectorAll('.ledger-row[data-anchor]')).toHaveLength(25))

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
    await vi.waitFor(() => expect(host.querySelectorAll('.ledger-row[data-anchor]')).toHaveLength(25))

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
    await vi.waitFor(() => expect(host.querySelectorAll('.ledger-row[data-anchor]')).toHaveLength(100))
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
    await vi.waitFor(() => expect(host.textContent).toContain('当前结论与下一步'))
    expect(router.currentRoute.value.name).toBe('nodes-detail')
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes'))
    await vi.waitFor(() => expect(host.querySelectorAll('.ledger-row[data-anchor]')).toHaveLength(100))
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
      if (path === '/api/v1/subscriptions') return sourcePage as never
      if (path === '/api/v1/ip-risk/policies') return policyPage as never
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
    expect([...host.querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent?.includes('探测所选'))).toBeUndefined()
    expect([...host.querySelectorAll<HTMLInputElement>('[data-anchor] input[type="checkbox"]')].every(input => !input.checked)).toBe(true)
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
    await vi.waitFor(() => expect(host.textContent).toContain('当前结论与下一步'))
    const evidence = [...host.querySelectorAll<HTMLElement>('summary')].find(summary => summary.textContent?.includes('各项测量与平台证据'))!
    await click(evidence)
    const measurement = [...host.querySelectorAll<HTMLElement>('.measure')].find(el => el.querySelector('strong')?.textContent === '测速')!
    expect(measurement.textContent).toContain('检测失败')
    expect(measurement.textContent).not.toContain('999 KiB/s')
    expect(measurement.textContent).toContain('仅历史测速 · 321 KiB/s')
  })

  it('opens a named speed confirmation without changing checked selection or focused trend', async () => {
    const post = vi.mocked(api.post)
    setupReads(undefined, () => ({ kinds: ['baseline', 'speed'] }))
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const row = host.querySelector<HTMLElement>('[data-anchor="n0"]')!
    await click(row.querySelector<HTMLInputElement>('input[type="checkbox"]')!)
    const trend = [...row.querySelectorAll<HTMLButtonElement>('button')].find(el => /查看趋势|查看中/.test(el.textContent ?? ''))!
    await click(trend)
    const checked = row.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked
    const pressed = trend.getAttribute('aria-pressed')
    const speed = [...row.querySelectorAll<HTMLButtonElement>('button')].find(el => /测速|Speed test/.test(el.textContent ?? ''))!
    await click(speed)
    await vi.waitFor(() => expect(dialog().textContent).toContain('Node n0'))
    const traffic = dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!
    expect(traffic.checked).toBe(false)
    expect(button('确认提交', dialog()).disabled).toBe(true)
    await click(traffic)
    expect(button('确认提交', dialog()).disabled).toBe(false)
    expect(row.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(checked)
    expect(trend.getAttribute('aria-pressed')).toBe(pressed)
    expect(post).not.toHaveBeenCalled()
    await click(button('取消', dialog()))
    expect(post).not.toHaveBeenCalled()
  })

  it('sends latency and speed ordering through the server query', async () => {
    const get = setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const sort = host.querySelector<HTMLSelectElement>('select[aria-label="排序"]')!
    expect(sort).toBeTruthy()
    sort.value = 'latency_ms:asc'; sort.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(get.mock.calls.some(call => call[0] === '/api/v1/nodes' && call[1]?.params?.sort_by === 'latency_ms')).toBe(true))
    expect(get.mock.calls.find(call => call[0] === '/api/v1/nodes' && call[1]?.params?.sort_by === 'latency_ms')?.[1]?.params).toMatchObject({ sort_by: 'latency_ms', sort_order: 'asc' })
    sort.value = 'speed_kib_s:desc'; sort.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(get.mock.calls.some(call => call[1]?.params?.sort_by === 'speed_kib_s' && call[1]?.params?.sort_order === 'desc')).toBe(true))
    sort.value = 'speed_kib_s:asc'; sort.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(get.mock.calls.some(call => call[1]?.params?.sort_by === 'speed_kib_s' && call[1]?.params?.sort_order === 'asc')).toBe(true))
  })

  it('debounces search, flushes on Enter, and prevents unmeasured plus minimum speed together', async () => {
    const get = setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const search = host.querySelector<HTMLInputElement>('input[type="search"]')!
    const before = get.mock.calls.filter(call => call[0] === '/api/v1/nodes').length
    search.value = 'tokyo'; search.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.advanceTimersByTimeAsync(249)
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes')).toHaveLength(before)
    await vi.advanceTimersByTimeAsync(1)
    await vi.waitFor(() => expect(get.mock.calls.some(call => call[1]?.params?.search === 'tokyo')).toBe(true))
    search.value = 'osaka'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    search.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(get.mock.calls.some(call => call[1]?.params?.search === 'osaka')).toBe(true))
    await click(button('筛选', host))
    const min = [...document.querySelectorAll<HTMLInputElement>('input[type="number"]')].find(el => el.closest('label')?.textContent?.includes('最低速度'))!
    min.value = '10'; min.dispatchEvent(new Event('change', { bubbles: true }))
    const unmeasured = [...document.querySelectorAll<HTMLSelectElement>('select')].find(el => el.querySelector('option[value="unmeasured"]'))!
    unmeasured.value = 'unmeasured'; unmeasured.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(min.value).toBe('')
    await click(button('完成', dialog()))
    search.value = 'clear-me'; search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    const clearSearch = [...host.querySelectorAll<HTMLButtonElement>('button')].find(button => button.getAttribute('aria-label') === '清空搜索')!
    expect(clearSearch).toBeTruthy()
    await click(clearSearch)
    expect(search.value).toBe('')
  })

  it('keeps source filtering in the primary toolbar and loads source options once', async () => {
    const get = setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const source = [...host.querySelectorAll<HTMLButtonElement>('button.multi-trigger')].find(button => button.textContent?.includes('来源'))!
    expect(source).toBeTruthy()
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/subscriptions')).toHaveLength(1)
    expect(get.mock.calls.some(call => /^\/api\/v1\/subscriptions\//.test(call[0]))).toBe(false)
    await click(source)
    expect([...document.querySelectorAll<HTMLElement>('[role="dialog"] label')].some(label => label.textContent?.includes('Primary source'))).toBe(true)
  })

  it('keeps explicit selection with a filter warning and clears implicit all-match selection', async () => {
    setupReads()
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    await click(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input[type="checkbox"]')!)
    await click(button('筛选', host))
    await click([...document.querySelectorAll<HTMLButtonElement>('button.multi-trigger')].find(el => el.textContent?.includes('协议'))!)
    const trojan = [...document.querySelectorAll<HTMLElement>('[role="dialog"] label')].find(el => el.textContent?.trim() === 'trojan')!
    const trojanCheckbox = trojan.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    await click(trojanCheckbox)
    expect(trojanCheckbox.checked).toBe(true)
    await click(button('完成', dialog()))
    await click(button('完成', dialog()))
    await vi.waitFor(() => {
      expect(String(router.currentRoute.value.query.protocol)).toBe('trojan')
      expect(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input[type="checkbox"]')?.checked).toBe(true)
    })
    expect(host.textContent).toContain('范围外')
    const chip = [...host.querySelectorAll<HTMLButtonElement>('[aria-label="生效条件"] button[aria-label^="移除"]')]
      .find(button => button.textContent?.includes('trojan'))!
    expect(chip).toBeTruthy()
    await click(chip)
    const selectAll = button('选中全部匹配中的可探测节点', host)
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.protocol).toBeUndefined()
      expect(chip.isConnected).toBe(false)
      expect(selectAll.disabled).toBe(false)
    })
    await click(button('清除', host))
    await click(selectAll)
    await vi.waitFor(() => expect(button('探测所选', host).textContent).toContain('(100)'))
    await click(button('筛选', host))
    await click([...document.querySelectorAll<HTMLButtonElement>('button.multi-trigger')].find(el => el.textContent?.includes('协议'))!)
    const ss = [...document.querySelectorAll<HTMLElement>('[role="dialog"] label')].find(el => el.textContent?.trim() === 'ss')!
    await click(ss.querySelector<HTMLInputElement>('input')!)
    await click(button('完成', dialog()))
    await click(button('完成', dialog()))
    await vi.waitFor(() => {
      expect(String(router.currentRoute.value.query.protocol)).toBe('ss')
      expect(host.textContent).toMatch(/范围已更改|scope changed|范围选择/)
      expect(host.querySelector<HTMLInputElement>('[data-anchor="n0"] input[type="checkbox"]')?.checked).toBe(false)
    })
    expect([...host.querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent?.includes('探测所选'))).toBeUndefined()
  })

  it('does not replace rows or focus when polling membership changes before explicit refresh', async () => {
    const readOptions: ReadOptions = { listRows: [rows[0], rows[1]] }
    const get = setupReads(undefined, undefined, readOptions)
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const row = host.querySelector<HTMLElement>('[data-anchor="n0"]')!
    const trend = [...row.querySelectorAll<HTMLButtonElement>('button')].find(el => /查看趋势|查看中/.test(el.textContent ?? ''))!
    await click(trend)
    const focusedControl = [...row.querySelectorAll<HTMLButtonElement>('button')].find(el => /测速|Speed test/.test(el.textContent ?? ''))!
    focusedControl.focus()
    readOptions.listRows = [node('replacement'), rows[1]]
    await vi.advanceTimersByTimeAsync(10000)
    expect(host.querySelector('[data-anchor="n0"]')).toBe(row)
    expect(host.querySelector('[data-anchor="replacement"]')).toBeNull()
    expect(document.activeElement).toBe(focusedControl)
    expect(focusedControl.getAttribute('aria-disabled')).toBe('true')
    expect(trend.getAttribute('aria-pressed')).toBe('true')
    await click(button('刷新', host))
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="replacement"]')).not.toBeNull())
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes').length).toBeGreaterThan(2)
  })

  it('holds the current ledger on node_sort_evidence_changed and unlocks after refresh', async () => {
    const readOptions: ReadOptions = { listRows: [rows[0], rows[1]] }
    const get = setupReads(undefined, undefined, readOptions)
    const original = get.getMockImplementation()!
    let rejectNextList = false
    get.mockImplementation(async (path, request) => {
      if (path === '/api/v1/nodes' && rejectNextList) {
        rejectNextList = false
        throw new ApiError(409, 'node_sort_evidence_changed', 'sort evidence changed')
      }
      return original(path, request)
    })
    await mount('/nodes')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n0"]')).not.toBeNull())
    const row = host.querySelector<HTMLElement>('[data-anchor="n0"]')!
    const speed = [...row.querySelectorAll<HTMLButtonElement>('button')].find(button => /测速|Speed test/.test(button.textContent ?? ''))!
    speed.focus()
    rejectNextList = true
    await vi.advanceTimersByTimeAsync(10000)
    expect(host.querySelector('[data-anchor="n0"]')).toBe(row)
    expect(document.activeElement).toBe(speed)
    expect(host.textContent).toContain('排序、匹配结果或探测资格需要刷新')
    expect(speed.getAttribute('aria-disabled')).toBe('true')
    const post = vi.mocked(api.post)
    await click(speed)
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    expect(post).not.toHaveBeenCalled()
    await click(button('刷新', host))
    await vi.waitFor(() => expect(speed.getAttribute('aria-disabled')).toBeNull())
    expect(host.querySelector('[data-anchor="n0"]')).toBe(row)
  })

  it('patches only changed connection fields plus expected revision and display name', async () => {
    const fixture = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    setupReads(() => fixture)
    const patch = vi.spyOn(api, 'patch').mockResolvedValue({ node: fixture } as never)
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const inputs = [...host.querySelectorAll<HTMLInputElement>('input')]
    const byValue = (value: string) => inputs.find(input => input.value === value)!
    const name = byValue('Original')
    const server = byValue('one.example')
    name.value = 'Renamed'; name.dispatchEvent(new Event('input', { bubbles: true }))
    server.value = 'two.example'; server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(patch).toHaveBeenCalledTimes(1))
    expect(patch.mock.calls[0][1]).toEqual({ display_name: 'Renamed', server: 'two.example', expected_connection_revision: 7, expected_display_name: 'Original' })
  })

  it('keeps the connection draft after 409 without replaying the PATCH', async () => {
    const fixture = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    setupReads(() => fixture)
    const patch = vi.spyOn(api, 'patch').mockRejectedValue(new ApiError(409, 'conflict', 'conflict'))
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const server = [...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'one.example')!
    server.value = 'two.example'; server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(host.textContent).toContain('连接或名称已改变'))
    expect(server.value).toBe('two.example')
    expect(patch).toHaveBeenCalledTimes(1)
  })

  it('rebases an edited draft onto the latest connection after an explicit conflict review', async () => {
    const initial = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    let current = initial
    const get = setupReads(() => current)
    const patch = vi.spyOn(api, 'patch')
      .mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))
      .mockResolvedValueOnce({ node: { ...current, server: 'two.example', connection_revision: 9 } } as never)
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const server = [...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'one.example')!
    server.value = 'two.example'; server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(host.textContent).toMatch(/连接或名称已改变|connection or name changed/))
    current = node('n0', { display_name: 'Latest', server: 'latest.example', port: 8443, connection_revision: 8 })
    await click(button('读取最新版本', host))
    await vi.waitFor(() => expect(host.textContent).toContain('Latest'))
    expect(host.textContent).toContain('8')
    expect(host.textContent).toContain('latest.example:8443')
    await click(button('保留改动并核对新草稿', host))
    expect([...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'Latest')).toBeTruthy()
    expect([...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'two.example')).toBeTruthy()
    await saveConnection()
    await vi.waitFor(() => expect(patch).toHaveBeenCalledTimes(2))
    expect(patch.mock.calls[1][1]).toEqual({ server: 'two.example', expected_connection_revision: 8, expected_display_name: 'Latest' })
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0').length).toBeGreaterThanOrEqual(2)
  })
  it('reports saved-but-unreadable connection state and never repeats PATCH', async () => {
    const fixture = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    let reads = 0
    const get = setupReads(() => {
      reads++
      if (reads >= 2) throw Error('readback failed')
      return fixture
    })
    const patch = vi.spyOn(api, 'patch').mockResolvedValue({ node: fixture } as never)
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const server = [...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'one.example')!
    server.value = 'two.example'; server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(host.textContent).toContain('保存已完成，但读回失败'))
    expect(reads).toBe(2)
    const beforeRetry = get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0').length
    await click(button('重试', host))
    await vi.waitFor(() => expect(reads).toBe(3))
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0').length).toBe(beforeRetry + 1)
    expect(patch).toHaveBeenCalledTimes(1)
  })

  it('keeps the selected trend independent from a successful row speed run and restores it on return', async () => {
    const post = vi.mocked(api.post).mockResolvedValue({ run_id: 'run-n0' } as never)
    setupReads(undefined, undefined, {
      listRows: [
        node('n0', { connection_revision: 2 }),
        node('n1', { connection_revision: 3, capabilities: { baseline: { verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false, latency_ms: 42 } } }),
        ...rows.slice(2),
      ],
    })
    await mount('/nodes?protocol=ss')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n1"]')).not.toBeNull())
    const n1 = host.querySelector<HTMLElement>('[data-anchor="n1"]')!
    const n1Checkbox = n1.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    await click(n1Checkbox)
    await vi.waitFor(() => {
      expect(button('探测所选', host).textContent).toContain('(1)')
      expect(router.currentRoute.value.query.selection).toEqual(expect.stringMatching(/\S/))
    })
    const selectionToken = router.currentRoute.value.query.selection
    const n1Trend = [...n1.querySelectorAll<HTMLButtonElement>('button')].find(button => /查看趋势|查看中/.test(button.textContent ?? ''))!
    await click(n1Trend)
    await vi.waitFor(() => expect(n1Trend.getAttribute('aria-pressed')).toBe('true'))
    const n0 = host.querySelector<HTMLElement>('[data-anchor="n0"]')!
    await click([...n0.querySelectorAll<HTMLButtonElement>('button')].find(button => /测速|Speed test/.test(button.textContent ?? ''))!)
    await vi.waitFor(() => expect(dialog().textContent).toContain('Node n0'))
    await click(dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!)
    expect(n1.classList.contains('is-current')).toBe(true)
    expect(n1Checkbox.checked).toBe(true)
    await click(button('确认提交', dialog()))
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('probes-detail'))
    expect(post.mock.calls[0][1]).toMatchObject({ node_logical_ids: ['n0'], manual_speed: true })
    await router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('nodes'))
    expect(router.currentRoute.value.query.selection).toBe(selectionToken)
    expect(String(router.currentRoute.value.query.protocol)).toBe('ss')
    await vi.waitFor(() => expect(host.querySelector('[data-anchor="n1"]')).not.toBeNull())
    const restored = host.querySelector<HTMLElement>('[data-anchor="n1"]')!
    expect(restored.classList.contains('is-current')).toBe(true)
    expect(restored.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(true)
    expect([...restored.querySelectorAll<HTMLButtonElement>('button')].find(button => /查看趋势|查看中/.test(button.textContent ?? ''))?.getAttribute('aria-pressed')).toBe('true')
  })
  it('does not blindly replay an ambiguous run POST and instructs a task-list check', async () => {
    setupReads()
    const post = vi.mocked(api.post).mockRejectedValue(new Error('ambiguous transport failure'))
    await mountLaunch({ ids: ['n0'], speed: true, targetName: 'Node n0' })
    await vi.waitFor(() => expect(button('确认提交', dialog()).disabled).toBe(true))
    const traffic = dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!
    expect(traffic).toBeTruthy()
    await click(traffic)
    expect(button('确认提交', dialog()).disabled).toBe(false)
    await click(button('确认提交', dialog()))
    await vi.waitFor(() => expect(dialog().textContent).toMatch(/任务列表|task list/))
    expect(post).toHaveBeenCalledTimes(1)
    expect(post.mock.calls[0][2]?.headers).toHaveProperty('Idempotency-Key')
    expect([...dialog().querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent?.includes('确认提交'))).toBeUndefined()
    app?.unmount(); app = undefined
    await mountLaunch({ ids: ['n0'], speed: true, targetName: 'Node n0' })
    await vi.waitFor(() => expect(button('确认提交', dialog()).disabled).toBe(true))
    await click(dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!)
    await click(button('确认提交', dialog()))
    await vi.waitFor(() => expect([...dialog().querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent?.includes('确认提交'))).toBeUndefined())
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('marks a committed readback failure as saved and retries only the detail GET', async () => {
    const fixture = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    const get = setupReads(() => fixture)
    const patch = vi.spyOn(api, 'patch').mockRejectedValue(new ApiError(500, 'node_connection_committed_readback_failed', 'committed but readback failed'))
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const server = [...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'one.example')!
    server.value = 'two.example'
    server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(host.textContent).toContain('保存已完成，但读回失败'))
    expect(host.querySelector('button.primary')).toBeNull()
    expect(host.textContent).not.toContain('连接版本已更新')
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0')).toHaveLength(1)
    await click(button('重试', host))
    await vi.waitFor(() => expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0')).toHaveLength(2))
    expect(patch).toHaveBeenCalledTimes(1)
    expect(host.textContent).toContain('保存成功')
    expect(host.textContent).not.toContain('连接版本已更新')
    expect(host.querySelector('button.primary')).toBeNull()
  })

  it('keeps an ordinary 500 save outcome unknown without replaying on form submit', async () => {
    const fixture = node('n0', { display_name: 'Original', server: 'one.example', port: 443, connection_revision: 7 })
    const get = setupReads(() => fixture)
    const patch = vi.spyOn(api, 'patch').mockRejectedValue(new ApiError(500, 'internal_error', 'internal error'))
    await mount('/nodes/n0/edit')
    await vi.waitFor(() => expect(host.querySelector<HTMLInputElement>('input')).not.toBeNull())
    const server = [...host.querySelectorAll<HTMLInputElement>('input')].find(input => input.value === 'one.example')!
    server.value = 'two.example'
    server.dispatchEvent(new Event('input', { bubbles: true }))
    await saveConnection()
    await vi.waitFor(() => expect(host.textContent).toContain('保存结果未知'))
    expect(server.value).toBe('two.example')
    expect(host.textContent).not.toContain('保存成功')
    expect(host.querySelector('button.primary')).toBeNull()
    expect([...host.querySelectorAll<HTMLButtonElement>('button')].some(button => button.textContent?.includes('重试'))).toBe(false)
    expect(get.mock.calls.filter(call => call[0] === '/api/v1/nodes/n0')).toHaveLength(1)
    host.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(patch).toHaveBeenCalledTimes(1)
  })
})
