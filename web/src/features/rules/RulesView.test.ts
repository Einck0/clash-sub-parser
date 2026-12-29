// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import RulesView from './RulesView.vue'
import type { Category, Rule } from './model'
import { ruleNavigation } from './navigation'

const mocks = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), patch: vi.fn(), put: vi.fn(), delete: vi.fn(),
  ApiError: class ApiError extends Error {
    status: number
    code = 'request_failed'
    constructor(status = 500, message = 'request failed') { super(message); this.status = status }
  },
}))
vi.mock('@/api/client', () => ({
  api: mocks,
  errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed',
  ApiError: mocks.ApiError,
}))
vi.mock('@/router', () => ({ backToList: vi.fn() }))
vi.mock('../auth/session', () => ({ session: { generation: 0 } }))

const categories: Category[] = [{ id: 'cat-a', name: 'Routing', sort_order: 10 }]
const rules: Rule[] = [
  { id: 'rule-video', revision_id: 'rev-9', category_id: 'cat-a', name: 'Video domains', expression: 'DOMAIN-SUFFIX,video.invalid', target_group_id: 'group-a', position: 0, enabled: true },
  { id: 'rule-office', revision_id: 'rev-9', category_id: 'cat-a', name: 'Office network', expression: 'IP-CIDR,10.0.0.0/8,no-resolve', target_group_id: 'group-a', position: 1, enabled: true },
  { id: 'rule-other', revision_id: 'rev-9', category_id: 'cat-a', name: 'Other domains', expression: 'DOMAIN,other.invalid', target_group_id: 'group-a', position: 2, enabled: true },
]
const workspaceResponse = (items: Rule[] = rules) => ({
  revision_id: 'rev-9',
  policy_rules: structuredClone(items),
  total: items.length,
  categories: structuredClone(categories),
  workspace_version: 'workspace-v7',
})
const groupsResponse = () => ({ items: [{ id: 'group-a', name: 'Primary', position: 0 }], total: 1, page: 1, page_size: 100 })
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
function field(root: ParentNode, text: string) {
  const label = [...root.querySelectorAll<HTMLLabelElement>('label')].find(item => item.textContent?.trim().startsWith(text))
  const control = label?.querySelector<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>('input,select,textarea')
  if (!control) throw new Error(`field not found: ${text}`)
  return control
}
function setValue(control: HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement, value: string) {
  control.value = value
  control.dispatchEvent(new Event(control instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
}
async function mount(mode: 'list' | 'new' | 'edit' = 'list') {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/rules', name: 'rules', component: RulesView },
      { path: '/rules/:id', name: 'rules-detail', component: RulesView },
      { path: '/rules/:id/:action', name: 'rules-action', component: RulesView },
    ],
  })
  const location = mode === 'new'
    ? { name: 'rules-detail', params: { id: 'new' } }
    : mode === 'edit'
      ? { name: 'rules-detail', params: { id: 'rule-video' } }
      : { name: 'rules', query: { type: ['DOMAIN-SUFFIX'], target: ['group-a'] } }
  await router.push(location)
  await router.isReady()
  app = createApp({ render: () => h(RouterView, { key: router.currentRoute.value.path }) })
  app.use(router)
  app.mount(container)
  await settle()
}

beforeEach(() => {
  vi.clearAllMocks()
  Object.assign(ruleNavigation, { search: '', category: '', collapsed: [], feedback: '', changed: '' })
  originalLocale = locale.value
  setLocale('en-US')
  container = document.createElement('div')
  document.body.append(container)
  mocks.get.mockImplementation(async (path: string) => {
    if (path === '/api/v1/policies/rules') return workspaceResponse()
    if (path === '/api/v1/policies/categories') return structuredClone(categories)
    if (path === '/api/v1/policies/groups') return groupsResponse()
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
    await settle()
    await vi.waitFor(() => expect(search!.value).toBe('Office network'))
    expect(router.currentRoute.value.query.search).toBeUndefined()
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
    const switchButton = article.querySelector<HTMLButtonElement>('[role="switch"]')
    expect(switchButton?.getAttribute('aria-checked')).toBe('true')
    const actionsButton = article.querySelector<HTMLButtonElement>('[aria-label="Rule actions"]')
    expect(actionsButton).not.toBeNull()
    actionsButton!.click()
    await settle()
    const actions = dialog()
    expect(button(actions, 'Edit')).toBeTruthy()
    expect(button(actions, 'Move to')).toBeTruthy()
    expect(button(actions, 'Delete')).toBeTruthy()
    expect(mocks.patch).not.toHaveBeenCalled()
  })

  it('uses the complete revision ledger and renders no adjacent movement buttons under filters', async () => {
    await mount()

    expect(mocks.get).toHaveBeenCalledWith('/api/v1/policies/rules', { params: { kind: 'policy', workspace: true }, signal: expect.any(AbortSignal) })
    expect(container.textContent).toContain('1 / 3')
    expect(container.textContent).toContain('Video domains')
    expect(container.textContent).not.toContain('Office network')
    const movement = [...container.querySelectorAll<HTMLButtonElement>('button')].filter(item => item.textContent?.trim() === 'Up' || item.textContent?.trim() === 'Down')
    expect(movement.length).toBe(0)
    expect(mocks.patch).not.toHaveBeenCalled()
  })

  it('toggles a rule with only enabled and the workspace version, without replaying after a failed read', async () => {
    await mount()
    const article = container.querySelector<HTMLElement>('[data-anchor="rule-video"]')
    const toggle = article?.querySelector<HTMLButtonElement>('[role="switch"]')
    expect(toggle).not.toBeNull()
    mocks.patch.mockResolvedValue({})
    mocks.get.mockImplementationOnce(async (path: string) => {
      if (path === '/api/v1/policies/rules') throw new Error('follow-up read failed')
      if (path === '/api/v1/policies/groups') return groupsResponse()
      throw new Error(`unexpected GET ${path}`)
    })

    toggle!.click()
    await vi.waitFor(() => expect(mocks.patch).toHaveBeenCalledTimes(1))
    expect(mocks.patch).toHaveBeenCalledWith('/api/v1/policies/rules/rule-video', { enabled: false }, { headers: { 'If-Rulebook-Version': 'workspace-v7' } })
    await vi.waitFor(() => expect(container.textContent).toContain('Load latest data'))
    expect(mocks.patch).toHaveBeenCalledTimes(1)

    const readsBeforeRetry = mocks.get.mock.calls.length
    button(container, 'Load latest data').click()
    await vi.waitFor(() => expect(mocks.get.mock.calls.length).toBeGreaterThan(readsBeforeRetry))
    await settle()
    expect(mocks.patch).toHaveBeenCalledTimes(1)
  })

  it('creates a default expression with explicit DIRECT and end placement', async () => {
    await mount('new')
    const kind = field(container, 'Match type') as HTMLSelectElement
    const value = field(container, 'Match value') as HTMLInputElement
    const destination = field(container, 'Destination') as HTMLSelectElement
    const placement = field(container, 'Within category') as HTMLSelectElement

    expect(kind.value).toBe('DOMAIN-SUFFIX')
    setValue(value, 'example.com')
    setValue(destination, 'DIRECT')
    setValue(placement, 'end')
    await settle()
    mocks.post.mockResolvedValue({ id: 'rule-new' })
    button(container, 'Create rule').click()
    await vi.waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(1))

    expect(mocks.post).toHaveBeenCalledWith('/api/v1/policies/rules', {
      expression: 'DOMAIN-SUFFIX,example.com',
      category_id: '',
      category: '',
      name: '',
      builtin_target: 'DIRECT',
      enabled: true,
      placement: { kind: 'end' },
      kind: 'policy',
      revision_id: 'rev-9',
    }, { headers: { 'If-Rulebook-Version': 'workspace-v7' } })
  })

  it('keeps a 409 draft through latest-data loading without replaying the write', async () => {
    await mount('edit')
    const details = container.querySelector('details')
    expect(details).not.toBeNull()
    details!.open = true
    const name = field(container, 'Name (optional)') as HTMLInputElement
    setValue(name, 'Draft name')
    await settle()
    mocks.patch.mockRejectedValue(new mocks.ApiError(409, 'rulebook changed'))
    button(container, 'Save changes').click()
    await vi.waitFor(() => expect(container.textContent).toContain('Rulebook changed. Nothing submitted.'))
    expect(mocks.patch).toHaveBeenCalledTimes(1)
    expect(button(container, 'Save changes').disabled).toBe(true)
    expect(name.value).toBe('Draft name')
    expect(container.textContent).toContain('Load latest data')

    button(container, 'Load latest data').click()
    await settle()
    await vi.waitFor(() => expect(container.textContent).toContain('Latest data loaded'))
    expect(button(container, 'Save changes').disabled).toBe(true)
    expect(button(container, 'Compared — continue editing')).toBeTruthy()
    button(container, 'Compared — continue editing').click()
    await settle()
    expect(button(container, 'Save changes').disabled).toBe(false)
    expect(mocks.patch).toHaveBeenCalledTimes(1)
  })

  it('keeps a historical expression raw when only name changes', async () => {
    const historical: Rule = { ...rules[0]!, expression: 'RULE-SET,provider,no-resolve' }
    mocks.get.mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/rules') return workspaceResponse([historical, ...rules.slice(1)])
      if (path === '/api/v1/policies/categories') return structuredClone(categories)
      if (path === '/api/v1/policies/groups') return groupsResponse()
      throw new Error(`unexpected GET ${path}`)
    })
    await mount('edit')
    const raw = container.querySelector<HTMLTextAreaElement>('textarea')
    expect(raw?.value).toBe('RULE-SET,provider,no-resolve')
    const details = container.querySelector('details')
    expect(details).not.toBeNull()
    details!.open = true
    setValue(field(container, 'Name (optional)'), 'Historical renamed')
    await settle()
    mocks.patch.mockResolvedValue({})
    button(container, 'Save changes').click()
    await vi.waitFor(() => expect(mocks.patch).toHaveBeenCalledTimes(1))
    expect(mocks.patch).toHaveBeenCalledWith('/api/v1/policies/rules/rule-video', { name: 'Historical renamed' }, { headers: { 'If-Rulebook-Version': 'workspace-v7' } })
  })

  it('moves a filtered rule by reference to a hidden row and sends placement only', async () => {
    await mount()
    await router.push({ name: 'rules' })
    await settle()
    const search = container.querySelector<HTMLInputElement>('input[type="search"]')
    expect(search).not.toBeNull()
    setValue(search!, 'Office network')
    await settle()
    await vi.waitFor(() => expect(container.querySelectorAll('article')).toHaveLength(1))
    const article = container.querySelector<HTMLElement>('[data-anchor="rule-office"]')
    const actions = article?.querySelector<HTMLButtonElement>('[aria-label="Rule actions"]')
    expect(actions).not.toBeNull()
    actions!.click()
    await settle()
    const actionDialog = dialog()
    button(actionDialog, 'Move to').click()
    await settle()
    const moveDialog = dialog()
    const kind = field(moveDialog, 'Within category') as HTMLSelectElement
    setValue(kind, 'before')
    await settle()
    const reference = field(moveDialog, 'Reference rule') as HTMLSelectElement
    expect([...reference.options].some(option => option.value === 'rule-video')).toBe(true)
    setValue(reference, 'rule-video')
    await settle()
    mocks.patch.mockResolvedValue({})
    button(moveDialog, 'Save').click()
    await vi.waitFor(() => expect(mocks.patch).toHaveBeenCalledTimes(1))
    expect(mocks.patch).toHaveBeenCalledWith('/api/v1/policies/rules/rule-office', { placement: { kind: 'before', reference_id: 'rule-video' } }, { headers: { 'If-Rulebook-Version': 'workspace-v7' } })
  })
})
