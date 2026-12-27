// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import TaskEvidence from './TaskEvidence.vue'
import type { Item, Observation, Run } from './tasks'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/api/client', () => ({ api: mocks, errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed' }))

const run: Run = {
  id: 'run-1', source: 'manual', state: 'succeeded', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
  kinds: ['geo'], deadline_at: '2026-01-02T00:00:00Z', target_node_count: 30, progress_available: true,
}
const items: Item[] = Array.from({ length: 30 }, (_, index) => ({
  id: `item-${index + 1}`, state: 'completed', kind: index % 2 ? 'geo' : 'ai', node_logical_id: `node-${index + 1}`,
  verdict: index % 2 ? 'available' : 'restricted',
}))
const observations: Observation[] = Array.from({ length: 30 }, (_, index) => ({
  id: `observation-${index + 1}`, node_logical_id: `node-${index + 1}`, probe_run_id: 'run-1', kind: 'geo',
  verdict: 'available', observed_at: '2026-01-01T00:00:00Z', latency_ms: 20, redacted_summary: 'region evidence',
}))
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(yes => { resolve = yes })
  return { promise, resolve }
}
let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let router: ReturnType<typeof createRouter>
let originalLocale: typeof locale.value
const settle = async () => { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
const listReads = (path: string) => mocks.get.mock.calls.filter(([called]) => called === path).length
async function mount() {
  router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/probes/:id', name: 'probes-detail', component: {
    setup() { return () => h(TaskEvidence, { url: '/api/v1/probes/runs/run-1', run, tick: 0 }) },
  } }, { path: '/nodes/:id', name: 'nodes-detail', component: { template: '<div />' } }] })
  await router.push({ name: 'probes-detail', params: { id: 'run-1' }, query: { page: '2', kind: ['geo', 'ai'] } })
  await router.isReady()
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(container)
  await settle()
}

beforeEach(() => {
  vi.clearAllMocks()
  originalLocale = locale.value
  setLocale('en-US')
  container = document.createElement('div')
  document.body.append(container)
  mocks.get.mockImplementation(async (path: string, options?: { params?: Record<string, unknown> }) => {
    const rows = path.endsWith('/observations') ? observations : items
    const page = Number(options?.params?.page ?? 1)
    const pageSize = Number(options?.params?.page_size ?? 25)
    return { items: rows.slice((page - 1) * pageSize, page * pageSize), total: rows.length, page, page_size: pageSize }
  })
})
afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  setLocale(originalLocale)
})

describe('TaskEvidence query and collection filtering', () => {
  it('filters complete items, retains page two, changes to observations, and rejects a delayed old response', async () => {
    const delayedItems = deferred<unknown>()
    mocks.get.mockImplementation((path: string, options?: { params?: Record<string, unknown> }) => {
      if (path.endsWith('/items')) return delayedItems.promise
      const rows = path.endsWith('/observations') ? observations : items
      const page = Number(options?.params?.page ?? 1)
      const pageSize = Number(options?.params?.page_size ?? 25)
      return Promise.resolve({ items: rows.slice((page - 1) * pageSize, page * pageSize), total: rows.length, page, page_size: pageSize })
    })
    await mount()
    expect(container.textContent).not.toContain('node-1')
    expect(router.currentRoute.value.query.page).toBe('2')

    const view = container.querySelector<HTMLSelectElement>('select[aria-label="View"]')!
    view.value = 'true'
    view.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.view).toBe('observations')
      expect(router.currentRoute.value.query.page).toBe('1')
      expect(router.currentRoute.value.query.kind).toBeUndefined()
    })
    await vi.waitFor(() => expect(container.querySelector('[data-anchor="observation-1"]')).not.toBeNull())
    expect(container.textContent).toContain('node-1')
    expect(container.textContent).not.toContain('item-26')
    expect(container.querySelectorAll('[data-anchor^="item-"]')).toHaveLength(0)
    expect(listReads('/api/v1/probes/runs/run-1/observations')).toBe(1)

    delayedItems.resolve({ items, total: items.length, page: 1, page_size: 100 })
    await settle()
    expect(container.textContent).toContain('node-1')
    expect(container.textContent).not.toContain('item-26')
    expect(container.querySelectorAll('[data-anchor^="item-"]')).toHaveLength(0)
    expect(container.querySelector('[data-anchor="observation-1"]')).not.toBeNull()
  })

  it('restores filtered same-path history without rereading the complete items collection', async () => {
    await mount()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.kind).toEqual(['geo', 'ai'])
      expect(router.currentRoute.value.query.page).toBe('2')
    })
    await vi.waitFor(() => expect(container.querySelector('[data-anchor="item-26"]')).not.toBeNull())
    expect(container.querySelector('[data-anchor="item-1"]')).toBeNull()
    const reads = listReads('/api/v1/probes/runs/run-1/items')
    expect(reads).toBe(1)

    await router.push({ name: 'probes-detail', params: { id: 'run-1' }, query: { kind: ['geo'], page: '1' } })
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.kind).toEqual(['geo'])
      expect(router.currentRoute.value.query.page).toBe('1')
    })
    await vi.waitFor(() => {
      const anchors = [...container.querySelectorAll<HTMLElement>('[data-anchor^="item-"]')].map(anchor => anchor.dataset.anchor)
      expect(anchors).toEqual(Array.from({ length: 15 }, (_, i) => `item-${2 * i + 2}`))
    })

    await router.back()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.kind).toEqual(['geo', 'ai'])
      expect(router.currentRoute.value.query.page).toBe('2')
    })
    await vi.waitFor(() => {
      const anchors = [...container.querySelectorAll<HTMLElement>('[data-anchor^="item-"]')].map(anchor => anchor.dataset.anchor)
      expect(anchors).toEqual(['item-26', 'item-27', 'item-28', 'item-29', 'item-30'])
    })
    expect(listReads('/api/v1/probes/runs/run-1/items')).toBe(reads)
  })
})
