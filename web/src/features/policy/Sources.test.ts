// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { setLocale, locale } from '@/locale'
import Sources from './Sources.vue'
import type { Source } from './model'

vi.mock('@/api/client', () => ({ api: { get: vi.fn() } }))

let app: ReturnType<typeof createApp> | undefined
let container: HTMLDivElement
let originalLocale: typeof locale.value
const settle = async () => { for (let i = 0; i < 4; i++) { await Promise.resolve(); await nextTick() } }
const button = (text: string) => {
  const found = [...container.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.includes(text))
  if (!found) throw new Error(`button not found: ${text}`)
  return found
}

afterEach(() => {
  app?.unmount()
  app = undefined
  container.remove()
  setLocale(originalLocale)
})

describe('Sources component', () => {
  it('keeps an explicitly deleted loaded source out of the parent draft', async () => {
    originalLocale = locale.value
    setLocale('en-US')
    container = document.createElement('div')
    document.body.append(container)
    const state = reactive({ rows: [
      { id: 'source-direct', position: 0, kind: 'typed_builtin', operation: 'add', builtin_name: 'DIRECT' },
    ] as Source[] })
    app = createApp({
      render: () => h(Sources, {
        modelValue: state.rows,
        'onUpdate:modelValue': (rows: Source[]) => { state.rows = rows },
        groups: [], groupId: 'group-1', subscriptions: [], busy: false,
      }),
    })
    app.mount(container)
    await settle()

    button('Edit').click()
    await nextTick()
    button('Delete source').click()
    await settle()

    expect(state.rows).toEqual([])
    expect(container.textContent).toContain('No sources yet')
    expect(container.textContent).not.toContain('DIRECT')
  })
})
