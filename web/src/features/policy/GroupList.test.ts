// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale, locale } from '@/locale'
import GroupList from './GroupList.vue'
import type { Group } from './model'

const mocks = vi.hoisted(() => ({ get: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({
  api: mocks,
  errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed',
  ApiError: class ApiError extends Error { status = 500; code = 'request_failed' },
}))

const groups: Group[] = Array.from({ length: 30 }, (_, index) => ({
  id: `group-${index + 1}`, revision: 1, name: `Group ${index + 1}`,
  group_type: index % 2 ? 'urltest' : 'select', position: index,
  empty_fallback_pass: false, inherit_global_filter: index % 3 === 0,
  sources: [],
}))
let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let router: ReturnType<typeof createRouter>
let originalLocale: typeof locale.value
const settle = async () => { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }
const groupsReads = () => mocks.get.mock.calls.filter(([path]) => path === '/api/v1/policies/groups').length
function button(text: string, root: ParentNode = container) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes(text))
  if (!found) throw new Error(`button not found: ${text}`)
  return found
}
function dialog() {
  const found = document.body.querySelector<HTMLElement>('[role="dialog"]')
  if (!found) throw new Error('dialog not found')
  return found
}
async function mount(path = '/policy') {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/policy', name: 'policy', component: GroupList },
      { path: '/policy/:id', name: 'policy-detail', component: GroupList },
      { path: '/policy/:id/:action', name: 'policy-action', component: GroupList },
    ],
  })
  await router.push(path)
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
  mocks.get.mockImplementation(async (path: string) => {
    if (path === '/api/v1/policies/groups') return { items: structuredClone(groups), total: groups.length, page: 1, page_size: 100 }
    throw new Error(`unexpected GET ${path}`)
  })
})
afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  setLocale(originalLocale)
})

describe('GroupList query and collection filtering', () => {
  it('updates repeated multi-select filters, clears them, and keeps one complete collection read', async () => {
    await mount()
    const reads = groupsReads()
    expect(container.textContent).toContain('30 total')

    button('Type: All').click()
    await settle()
    const layer = dialog()
    const select = [...layer.querySelectorAll<HTMLLabelElement>('label')].find(item => item.textContent?.includes('Select'))!
    const urltest = [...layer.querySelectorAll<HTMLLabelElement>('label')].find(item => item.textContent?.includes('URL test'))!
    select.querySelector<HTMLInputElement>('input')!.click()
    await settle()
    urltest.querySelector<HTMLInputElement>('input')!.click()
    await settle()
    button('Done', layer).click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.type).toEqual(['select', 'urltest']))
    await settle()

    expect(container.textContent).toContain('30 / 30')
    expect(groupsReads()).toBe(reads)

    button('Type: 2 selected').click()
    await settle()
    button('Clear', dialog()).click()
    await settle()
    button('Done', dialog()).click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.type).toBeUndefined())
    await settle()
    expect(container.textContent).toContain('30 / 30')
    expect(groupsReads()).toBe(reads)
  })

  it('restores page two and repeated query keys through same-path history without rereading groups', async () => {
    await mount()
    const reads = groupsReads()
    await router.push({ name: 'policy', query: { type: ['select', 'urltest'], page: '2', page_size: '25' } })
    await settle()
    expect(router.currentRoute.value.query.type).toEqual(['select', 'urltest'])
    expect(router.currentRoute.value.query.page).toBe('2')
    expect(container.querySelector('[data-anchor="group-26"]')).not.toBeNull()
    expect(container.querySelector('[data-anchor="group-2"]')).toBeNull()
    expect(groupsReads()).toBe(reads)

    await router.push({ name: 'policy' })
    await settle()
    expect(router.currentRoute.value.fullPath).toBe('/policy')
    expect(container.querySelector('[data-anchor="group-1"]')).not.toBeNull()
    expect(groupsReads()).toBe(reads)

    await router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.query.page).toBe('2'))
    await settle()
    expect(router.currentRoute.value.query.type).toEqual(['select', 'urltest'])
    expect(groupsReads()).toBe(reads)
  })
})
