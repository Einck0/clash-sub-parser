// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import GroupEditor from './GroupEditor.vue'
import type { Group } from './model'

const mocks = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), patch: vi.fn(), put: vi.fn(), delete: vi.fn(),
}))
vi.mock('@/api/client', () => ({
  api: mocks,
  errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed',
  ApiError: class ApiError extends Error { status = 500; code = 'request_failed' },
}))
vi.mock('@/router', () => ({ backToList: vi.fn() }))

const saved: Group = {
  id: 'group-1', revision: 7, name: 'Loaded group', group_type: 'select', position: 2,
  inherit_global_filter: true, empty_fallback_pass: false,
  sources: [{ id: 'source-1', position: 0, kind: 'typed_builtin', operation: 'add', builtin_name: 'DIRECT' }],
}
const globalFilter = { empty_fallback_pass: true, spec: { conditions: [] } }
let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let router: ReturnType<typeof createRouter>
let originalLocale: typeof locale.value

const tick = async () => {
  for (let i = 0; i < 8; i++) {
    await Promise.resolve()
    await nextTick()
  }
}
function button(name: string) {
  const found = [...container.querySelectorAll('button')].find(item => item.textContent?.includes(name))
  if (!found) throw new Error(`button not found: ${name}`)
  return found
}
async function mount() {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/policy/:id', name: 'policy-detail', component: GroupEditor }],
  })
  await router.push('/policy/group-1')
  await router.isReady()
  app = createApp({ render: () => h(RouterView, { key: router.currentRoute.value.path }) })
  app.use(router)
  app.mount(container)
  await tick()
}

beforeEach(() => {
  vi.clearAllMocks()
  originalLocale = locale.value
  setLocale('en-US')
  container = document.createElement('div')
  document.body.append(container)
  mocks.get.mockImplementation(async (path: string) => {
    if (path === '/api/v1/policies/global-node-filter') return structuredClone(globalFilter)
    if (path === '/api/v1/policies/groups') return { items: [structuredClone(saved)], total: 1, page: 1, page_size: 100 }
    if (path === '/api/v1/policies/groups/group-1') return structuredClone(saved)
    if (path === '/api/v1/subscriptions') return { items: [], total: 0, page: 1, page_size: 100 }
    throw new Error(`unexpected GET ${path}`)
  })
})
afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  setLocale(originalLocale)
})

describe('GroupEditor component', () => {
  it('loads persisted sources into the draft and keeps edited payload after a failed save', async () => {
    mocks.patch.mockRejectedValue(new Error('save unavailable'))
    await mount()

    const name = container.querySelector<HTMLInputElement>('input[required]')
    expect(name).not.toBeNull()
    name!.value = 'Edited group'
    name!.dispatchEvent(new Event('input', { bubbles: true }))
    await tick()
    button('Save').click()
    await tick()

    expect(mocks.patch).toHaveBeenCalledTimes(1)
    expect(mocks.patch).toHaveBeenCalledWith('/api/v1/policies/groups/group-1', expect.objectContaining({
      name: 'Edited group', expected_revision: 7,
      sources: [{ id: 'source-1', operation: 'add', kind: 'typed_builtin', position: 0, builtin_name: 'DIRECT' }],
    }))
    expect(name!.value).toBe('Edited group')
    expect(container.textContent).toContain('Unsaved')
    expect(container.textContent).toContain('save unavailable')
  })

  it('does not let an older in-flight preview replace results for a later draft request', async () => {
    let resolveFirst!: (value: unknown) => void
    let resolveSecond!: (value: unknown) => void
    mocks.post
      .mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
      .mockImplementationOnce(() => new Promise(resolve => { resolveSecond = resolve }))
    await mount()

    button('Preview draft').click()
    await tick()
    const name = container.querySelector<HTMLInputElement>('input[required]')!
    name.value = 'Changed while resolving'
    name.dispatchEvent(new Event('input', { bubbles: true }))
    await tick()
    button('Preview draft').click()
    await tick()

    resolveSecond({ candidate_count: 2, excluded_count: 0, member_count: 1, node_count: 1,
      members: [{ kind: 'manual_node', display_name: 'Second response' }], selection_digest: 'second-digest' })
    await tick()
    resolveFirst({ candidate_count: 1, excluded_count: 0, member_count: 1, node_count: 1,
      members: [{ kind: 'manual_node', display_name: 'Stale response' }], selection_digest: 'stale-digest' })
    await tick()

    expect(container.textContent).toContain('Second response')
    expect(container.textContent).not.toContain('Stale response')
  })

  it('shows a recoverable fallback warning for an empty resolved group', async () => {
    mocks.post.mockResolvedValue({ candidate_count: 0, excluded_count: 0, member_count: 0, node_count: 0,
      members: [], diagnostics: [], selection_digest: 'empty-digest' })
    await mount()
    button('Preview draft').click()
    await tick()

    expect(container.textContent).toContain('No direct members')
    expect(container.textContent).toContain('empty group behavior')
  })
})
