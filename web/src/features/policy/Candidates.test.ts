// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale, locale } from '@/locale'
import Candidates from './Candidates.vue'
import type { Source } from './model'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/api/client', () => ({ api: mocks, errorText: (error: unknown) => error instanceof Error ? error.message : 'request failed' }))
vi.mock('../nodes/NodeFilters.vue', async () => {
  const { h } = await import('vue')
  return { default: (props: { filters: { scope: string } }) => h('label', [
    'scope', h('select', {
      'aria-label': 'Scope', value: props.filters.scope,
      onChange: (event: Event) => { props.filters.scope = (event.target as HTMLSelectElement).value },
    }, [h('option', { value: 'enabled_subscriptions' }, 'enabled'), h('option', { value: 'all_assets' }, 'all assets')]),
  ]) }
})

const items = Array.from({ length: 30 }, (_, index) => ({
  logical_id: `node-${index + 1}`, display_name: `Node ${index + 1}`, protocol: 'ss',
  active: true, health_status: 'healthy', network_class: 'residential',
}))
let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let originalLocale: typeof locale.value
const emitted: Array<{ rows: Source[]; names: Map<string, string> }> = []
const settle = async () => { for (let i = 0; i < 4; i++) { await Promise.resolve(); await nextTick() } }
const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')
const buttons = () => [...(dialog()?.querySelectorAll<HTMLButtonElement>('button') ?? [])]
function button(text: string) {
  const found = buttons().find(item => item.textContent?.includes(text))
  if (!found) throw new Error(`button not found: ${text}`)
  return found
}
async function mount() {
  app = createApp({
    render: () => h(Candidates, {
      replace: false,
      onClose: () => undefined,
      onApply: (rows: Source[], names: Map<string, string>) => emitted.push({ rows, names }),
    }),
  })
  app.mount(container)
  await settle()
}

beforeEach(() => {
  vi.clearAllMocks()
  originalLocale = locale.value
  setLocale('en-US')
  emitted.length = 0
  container = document.createElement('div')
  document.body.append(container)
  mocks.get.mockImplementation(async (path: string, options?: { params?: Record<string, unknown> }) => {
    if (path === '/api/v1/nodes') {
      const page = Number(options?.params?.page ?? 1)
      const pageSize = Number(options?.params?.page_size ?? 25)
      const result = pageSize === 100 ? items : items.slice((page - 1) * pageSize, page * pageSize)
      return { items: result, total: items.length, page, page_size: pageSize }
    }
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

describe('Candidates component', () => {
  it('distinguishes selecting the visible page from collecting the complete filtered scope', async () => {
    await mount()
    await settle()

    button('Select page').click()
    await settle()
    button('Append to draft').click()
    await settle()
    expect(emitted.at(-1)?.rows).toHaveLength(25)
    expect(emitted.at(-1)?.rows[0]).toMatchObject({ kind: 'manual_node', operation: 'add', node_logical_id: 'node-1' })

    button('Clear selection').click()
    await settle()
    button('Select all matches').click()
    await settle()
    button('Append to draft').click()
    await settle()

    expect(mocks.get.mock.calls.some(([path, options]) => path === '/api/v1/nodes' && options?.params?.page_size === 100)).toBe(true)
    expect(emitted.at(-1)?.rows).toHaveLength(30)
    expect(emitted.at(-1)?.rows.map(row => row.node_logical_id)).toContain('node-30')

    const scope = dialog()!.querySelector<HTMLSelectElement>('select[aria-label="Scope"]')!
    scope.value = 'all_assets'
    scope.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    expect(button('Append to draft').disabled).toBe(true)
    expect(dialog()!.textContent).toContain('Asset inventory is read-only')
  })

  it('keeps already selected draft candidates when filters change and preserves selection when scope returns', async () => {
    await mount()
    await settle()
    button('Select page').click()
    await settle()

    const scope = dialog()!.querySelector<HTMLSelectElement>('select[aria-label="Scope"]')!
    scope.value = 'all_assets'
    scope.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    expect(button('Append to draft').disabled).toBe(true)
    expect(dialog()!.textContent).toContain('Asset inventory is read-only')

    scope.value = 'enabled_subscriptions'
    scope.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    expect(button('Append to draft').disabled).toBe(false)
    expect(button('Append to draft').textContent).toContain('25')
    button('Append to draft').click()
    await settle()
    expect(emitted.at(-1)?.rows).toHaveLength(25)
  })
})
