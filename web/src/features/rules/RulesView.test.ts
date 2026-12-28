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
function button(root: ParentNode, text: string) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes(text))
  if (!found) throw new Error(`button not found: ${text}`)
  return found
}
function dialog(root: ParentNode = document.body) {
  const found = root.querySelector<HTMLElement>('[role="dialog"]')
  if (!found) throw new Error('dialog not found')
  return found
}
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
    const toggle = button(container, 'Category:')
    toggle.click()
    await settle()
    const layer = dialog()
    const routing = [...layer.querySelectorAll<HTMLLabelElement>('label')].find(item => item.textContent?.includes('Routing'))
    if (!routing) throw new Error('category option not found: Routing')
    const routingInput = routing.querySelector<HTMLInputElement>('input')
    if (!routingInput) throw new Error('category input not found: Routing')
    routingInput.click()
    await settle()
    button(layer, 'Done').click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.category).toEqual(['cat-a']))
    await settle()
    expect(container.textContent).toContain('3 / 3')
    expect(mocks.get).toHaveBeenCalledTimes(reads)

    button(container, 'Category:').click()
    await settle()
    const open = dialog()
    button(open, 'Clear').click()
    await settle()
    button(open, 'Done').click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.category).toBeUndefined())
    await settle()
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

  it('keeps the original position, status, target, and row actions when a non-first rule is filtered', async () => {
    await mount()
    await router.push({ name: 'rules' })
    await settle()

    const search = container.querySelector<HTMLInputElement>('input[type="search"]')
    expect(search).not.toBeNull()
    search!.value = 'Office network'
    search!.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.search).toBe('Office network'))
    await vi.waitFor(() => expect(container.querySelectorAll('article')).toHaveLength(1))
    await settle()

    const articles = [...container.querySelectorAll<HTMLElement>('article')]
    expect(articles).toHaveLength(1)
    const article = articles[0]!
    expect(article.dataset.anchor).toBe('rule-office')
    expect(article.textContent).toContain('Office network')
    expect(article.textContent).toContain('#2')
    expect(article.textContent).toContain('Enabled')
    expect(article.textContent).toContain('Primary')
    const filters = button(container, 'Filters')
    expect(filters.textContent).toContain('Filters')
    expect(button(article, 'Disable')).toBeTruthy()
    expect(button(article, 'Edit')).toBeTruthy()
    expect(button(article, 'Delete')).toBeTruthy()
    expect(button(article, 'Up').disabled).toBe(true)
    expect(button(article, 'Down').disabled).toBe(true)
    expect(mocks.put).not.toHaveBeenCalled()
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
