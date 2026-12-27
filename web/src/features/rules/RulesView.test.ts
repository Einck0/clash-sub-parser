// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import RulesView from './RulesView.vue'
import type { Category, Rule } from './model'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({
  api: mocks,
  errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed',
  ApiError: class ApiError extends Error { status = 500; code = 'request_failed' },
}))
vi.mock('@/router', () => ({ backToList: vi.fn() }))

const categories: Category[] = [{ id: 'cat-a', name: 'Routing', sort_order: 10 }]
const rules: Rule[] = [
  { id: 'rule-video', revision_id: 'rev-9', category_id: 'cat-a', name: 'Video domains', expression: 'DOMAIN-SUFFIX,video.invalid', target_group_id: 'group-a', position: 0, enabled: true },
  { id: 'rule-office', revision_id: 'rev-9', category_id: 'cat-a', name: 'Office network', expression: 'IP-CIDR,10.0.0.0/8,no-resolve', target_group_id: 'group-a', position: 1, enabled: true },
  { id: 'rule-other', revision_id: 'rev-9', category_id: 'cat-a', name: 'Other domains', expression: 'DOMAIN,other.invalid', target_group_id: 'group-a', position: 2, enabled: true },
]
let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let router: ReturnType<typeof createRouter>
let originalLocale: typeof locale.value
const settle = async () => { for (let i = 0; i < 5; i++) { await Promise.resolve(); await nextTick() } }
async function mount() {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/rules', name: 'rules', component: RulesView },
      { path: '/rules/:id', name: 'rules-detail', component: RulesView },
      { path: '/rules/:id/:action', name: 'rules-action', component: RulesView },
    ],
  })
  await router.push({ name: 'rules', query: { search: 'video', type: ['DOMAIN-SUFFIX'], target: ['group-a'] } })
  await router.isReady()
  app = createApp({ render: () => h(RouterView, { key: router.currentRoute.value.path }) })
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
  mocks.get.mockImplementation(async (path: string) => {
    if (path === '/api/v1/policies/rules') return { revision_id: 'rev-9', policy_rules: structuredClone(rules), total: rules.length }
    if (path === '/api/v1/policies/categories') return structuredClone(categories)
    if (path === '/api/v1/policies/groups') return { items: [{ id: 'group-a', name: 'Primary', position: 0 }], total: 1, page: 1, page_size: 100 }
    throw new Error(`unexpected GET ${path}`)
  })
})
afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  setLocale(originalLocale)
})

describe('RulesView component', () => {
  it('updates and resets multi-select filters from the rendered controls without rereading the ledger', async () => {
    await mount()
    await router.push({ name: 'rules' })
    await settle()
    const reads = mocks.get.mock.calls.length
    const toggle = [...container.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes('Category:'))!
    toggle.click()
    await settle()
    const layer = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    const routing = [...layer.querySelectorAll<HTMLLabelElement>('label')].find(item => item.textContent?.includes('Routing'))!
    routing.querySelector<HTMLInputElement>('input')!.click()
    await settle()
    [...layer.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes('Done'))!.click()
    await settle()
    expect(router.currentRoute.value.query.category).toEqual(['cat-a'])
    expect(container.textContent).toContain('3 / 3')
    expect(mocks.get).toHaveBeenCalledTimes(reads)

    const categoryToggle = [...container.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes('Category:'))!
    categoryToggle.click()
    await settle()
    const open = document.body.querySelector<HTMLElement>('[role="dialog"]')!
    [...open.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes('Clear'))!.click()
    await settle()
    [...open.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes('Done'))!.click()
    await settle()
    expect(router.currentRoute.value.query.category).toBeUndefined()
    expect(mocks.get).toHaveBeenCalledTimes(reads)
  })

  it('restores repeated same-path filters through clear and history without rereading the full ledger', async () => {
    await mount()
    const collectionReads = mocks.get.mock.calls.length

    await router.push({ name: 'rules', query: { type: ['DOMAIN-SUFFIX', 'IP-CIDR'], target: ['group-a'], page: '1' } })
    await settle()
    expect(router.currentRoute.value.query.type).toEqual(['DOMAIN-SUFFIX', 'IP-CIDR'])
    expect(container.textContent).toContain('2 / 3')
    expect(container.textContent).toContain('Video domains')
    expect(container.textContent).toContain('Office network')
    expect(mocks.get).toHaveBeenCalledTimes(collectionReads)

    await router.push({ name: 'rules' })
    await settle()
    expect(router.currentRoute.value.fullPath).toBe('/rules')
    expect(container.textContent).toContain('3 / 3')
    expect(mocks.get).toHaveBeenCalledTimes(collectionReads)

    await router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.query.type).toEqual(['DOMAIN-SUFFIX', 'IP-CIDR']))
    await settle()
    expect(container.textContent).toContain('2 / 3')
    expect(mocks.get).toHaveBeenCalledTimes(collectionReads)
  })

  it('uses the complete revision ledger but blocks reordering when multiple filters constrain the view', async () => {
    await mount()

    expect(mocks.get).toHaveBeenCalledWith('/api/v1/policies/rules', { params: { kind: 'policy' }, signal: expect.any(AbortSignal) })
    expect(container.textContent).toContain('1 / 3')
    expect(container.textContent).toContain('Video domains')
    expect(container.textContent).not.toContain('Office network')
    const movement = [...container.querySelectorAll<HTMLButtonElement>('button')].filter(item => item.textContent?.trim() === 'Up' || item.textContent?.trim() === 'Down')
    expect(movement.length).toBeGreaterThan(0)
    expect(movement.every(item => item.disabled)).toBe(true)
    expect(mocks.put).not.toHaveBeenCalledWith('/api/v1/policies/rules/reorder', expect.anything())
  })
})
