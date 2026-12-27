// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import TaskList from './TaskList.vue'
import type { Batch, Run } from './tasks'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({
  api: mocks,
  errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed',
}))

const runs: Run[] = Array.from({ length: 30 }, (_, index) => ({
  id: `run-${index + 1}`, source: 'manual', state: 'succeeded', created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z', kinds: index % 2 ? ['geo'] : ['ai'], deadline_at: '2026-01-02T00:00:00Z',
  target_node_count: 1, progress_available: false,
}))
const batches: Batch[] = Array.from({ length: 30 }, (_, index) => ({
  id: `batch-${index + 1}`, state: 'succeeded', created_at: '2026-01-01T00:00:00Z',
  generation: 1, window_at: '2026-01-01T00:00:00Z', run_ids: [],
  counts: { total_nodes: 1, dispatched_runs: 1, completed_runs: 1, skipped_nodes: 0 },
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
const listRead = (path: string) => mocks.get.mock.calls.filter(([called]) => called === path).length
async function mount() {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/probes', name: 'probes', component: TaskList },
      { path: '/probes/:id', name: 'probes-detail', component: { template: '<div />' } },
      { path: '/probes/:id/:action', name: 'probes-action', component: { template: '<div />' } },
      { path: '/nodes', name: 'nodes', component: { template: '<div />' } },
    ],
  })
  await router.push({ name: 'probes', query: { kind: ['geo', 'ai'], source: ['manual'], page: '2', page_size: '25' } })
  await router.isReady()
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(container)
  await settle()
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.useFakeTimers()
  originalLocale = locale.value
  setLocale('en-US')
  container = document.createElement('div')
  document.body.append(container)
  mocks.get.mockImplementation(async (path: string) => {
    if (path === '/api/v1/probes/pool') return { inventory_total: 30, candidate_total: 30, total_count: 30, probing_count: 0, queued_waiting_count: 0, healthy_count: 30, degraded_count: 0, unavailable_count: 0, untested_count: 0, undetermined_count: 0 }
    if (path === '/api/v1/probes/runs') return { items: runs, total: runs.length, page: 1, page_size: 100 }
    if (path === '/api/v1/probes/batches') return { items: batches, total: batches.length, page: 1, page_size: 100 }
    throw new Error(`unexpected GET ${path}`)
  })
})
afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  vi.clearAllTimers()
  vi.useRealTimers()
  setLocale(originalLocale)
})

describe('TaskList query modes', () => {
  it('keeps filtered run membership and page two, switches to batches, and ignores a delayed old run response', async () => {
    const oldRuns = deferred<unknown>()
    mocks.get.mockImplementation(async (path: string) => {
      if (path === '/api/v1/probes/pool') return { inventory_total: 30, candidate_total: 30, total_count: 30, probing_count: 0, queued_waiting_count: 0, healthy_count: 30, degraded_count: 0, unavailable_count: 0, untested_count: 0, undetermined_count: 0 }
      if (path === '/api/v1/probes/runs') return oldRuns.promise
      if (path === '/api/v1/probes/batches') return { items: batches, total: batches.length, page: 1, page_size: 100 }
      throw new Error(`unexpected GET ${path}`)
    })
    await mount()
    expect(container.textContent).not.toContain('run-26')
    expect(router.currentRoute.value.query.page).toBe('2')

    const mode = container.querySelector<HTMLSelectElement>('select[aria-label="Task list"]')!
    mode.value = 'true'
    mode.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    expect(router.currentRoute.value.query.list).toBe('batches')
    expect(container.textContent).toContain('batch-1')
    expect(container.textContent).not.toContain('run-1')

    oldRuns.resolve({ items: runs, total: runs.length, page: 1, page_size: 100 })
    await settle()
    expect(container.textContent).not.toContain('run-1')
    expect(listRead('/api/v1/probes/runs')).toBe(1)
    expect(listRead('/api/v1/probes/batches')).toBe(1)
  })
})
