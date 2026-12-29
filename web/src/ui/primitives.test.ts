// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { LongText, MultiSelect, Overlay, type Option } from './index'
import { layerReturnFocus } from './layers'

const options: readonly Option[] = [
  { value: 'residential', label: 'Residential network with a deliberately long label' },
  { value: 'datacenter', label: 'Datacenter' },
]

describe('public interaction primitives', () => {
  const apps: Array<ReturnType<typeof createApp>> = []
  afterEach(() => {
    for (const app of apps) app.unmount()
    apps.length = 0
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  it('reveals the full value in a real teleported dialog', async () => {
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({ render: () => h(LongText, { text: 'full-node-value-that-is-not-safe-to-truncate', label: 'Node value' }) })
    apps.push(app)
    app.mount(host)
    const readMore = host.querySelector('button') as HTMLButtonElement
    readMore.click()
    await nextTick()
    const dialog = document.body.querySelector('[role="dialog"]') as HTMLElement
    expect(dialog).toBeTruthy()
    expect(dialog.textContent).toContain('full-node-value-that-is-not-safe-to-truncate')
    expect(host.contains(dialog)).toBe(false)
  })

  it('closes only the topmost nested overlay on Escape and restores focus in stack order', async () => {
    const state = reactive({ outer: false, inner: false })
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h('main', [
        h('button', { id: 'open-outer', onClick: () => { state.outer = true } }, 'Open outer'),
        h(Overlay, { open: state.outer, title: 'Outer', onClose: () => { state.outer = false } }, {
          default: () => h('button', { id: 'open-inner', onClick: () => { state.inner = true } }, 'Open inner'),
        }),
        h(Overlay, { open: state.inner, title: 'Inner', onClose: () => { state.inner = false } }, {
          default: () => h('input', { id: 'inner-field', 'data-initial': true }),
        }),
      ]),
    })
    apps.push(app)
    app.mount(host)
    await nextTick()
    const opener = host.querySelector('#open-outer') as HTMLButtonElement
    opener.focus()
    opener.click()
    await nextTick()
    const innerOpener = document.body.querySelector('#open-inner') as HTMLButtonElement
    innerOpener.focus()
    innerOpener.click()
    await nextTick()
    await nextTick()
    expect(document.body.querySelectorAll('[role="dialog"]')).toHaveLength(2)
    expect(layerReturnFocus()).toBe(opener)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await nextTick()
    expect(state.inner).toBe(false)
    expect(state.outer).toBe(true)
    expect(document.body.querySelectorAll('[role="dialog"]')).toHaveLength(1)
    expect(layerReturnFocus()).toBe(opener)
    expect(document.activeElement).toBe(innerOpener)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await nextTick()
    expect(state.outer).toBe(false)
    expect(layerReturnFocus()).toBeNull()
    expect(document.activeElement).toBe(opener)
  })

  it('supports long options, multiple checks, and clear', async () => {
    const state = reactive({ selected: [] as string[] })
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h(MultiSelect, {
        label: 'Network class', options, modelValue: state.selected,
        'onUpdate:modelValue': (values: string[]) => { state.selected = values },
      }),
    })
    apps.push(app)
    app.mount(host)
    const trigger = host.querySelector('button') as HTMLButtonElement
    expect(trigger.getAttribute('aria-haspopup')).toBe('dialog')
    trigger.click()
    await nextTick()
    const dialog = document.body.querySelector('[role="dialog"]') as HTMLElement
    const checks = [...dialog.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')]
    expect(checks).toHaveLength(2)
    checks[0]!.click()
    await nextTick()
    checks[1]!.click()
    await nextTick()
    expect(state.selected).toEqual(['residential', 'datacenter'])
    expect(dialog.textContent).toContain('Residential network with a deliberately long label')
    const clear = [...dialog.querySelectorAll('button')].find(button => button.textContent?.includes('清空') || button.textContent?.includes('Clear')) as HTMLButtonElement
    expect(clear.disabled).toBe(false)
    clear.click()
    await nextTick()
    expect(state.selected).toEqual([])
  })
})
