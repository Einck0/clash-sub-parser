// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import Popover from './Popover.vue'

describe('Popover viewport positioning and keyboard', () => {
  const apps: Array<ReturnType<typeof createApp>> = []
  afterEach(() => {
    apps.forEach((app) => app.unmount())
    apps.length = 0
    document.body.innerHTML = ''
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  async function mount() {
    const container = document.createElement('div')
    container.style.overflow = 'hidden'
    document.body.append(container)
    const app = createApp({
      render: () => h(Popover, { panelClass: 'w-48' }, {
        trigger: () => h('button', { id: 'trigger' }, 'Actions'),
        default: () => [h('button', { id: 'first' }, 'First'), h('button', { id: 'second' }, 'Second')],
      }),
    })
    apps.push(app)
    app.mount(container)
    const trigger = container.querySelector('#trigger') as HTMLButtonElement
    vi.spyOn(trigger.parentElement!, 'getBoundingClientRect').mockReturnValue({ left: 300, right: 330, top: 240, bottom: 270, width: 30, height: 30, x: 300, y: 240, toJSON: () => ({}) })
    vi.stubGlobal('innerWidth', 340)
    vi.stubGlobal('innerHeight', 300)
    trigger.click()
    await nextTick()
    await nextTick()
    return { container, trigger, panel: document.body.querySelector('[role="menu"]') as HTMLElement }
  }

  it('teleports outside clipped card, positions inside viewport, moves focus and cleans on Escape', async () => {
    const nativeFocus = HTMLElement.prototype.focus
    const initialFocus = vi.fn()
    vi.spyOn(HTMLElement.prototype, 'focus').mockImplementation(function (this: HTMLElement, options?: FocusOptions) {
      if (this.id === 'first') initialFocus(this.closest<HTMLElement>('[data-popover-panel]')?.style.visibility, options)
      nativeFocus.call(this, options)
    })
    const { container, trigger, panel } = await mount()
    expect(panel).toBeTruthy()
    expect(container.contains(panel)).toBe(false)
    expect(panel.style.position).toBe('fixed')
    expect(Number.parseFloat(panel.style.left)).toBeGreaterThanOrEqual(8)
    expect(Number.parseFloat(panel.style.top)).toBeLessThan(300)
    expect(document.activeElement).toBe(panel.querySelector('#first'))
    expect(initialFocus).toHaveBeenCalledWith('visible', { preventScroll: true })
    panel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(document.body.querySelector('[role="menu"]')).toBeNull()
    expect(document.activeElement).toBe(trigger)
  })

  it('keeps an offscreen trigger closed instead of exposing a detached menu', async () => {
    const { trigger, panel } = await mount()
    panel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    vi.spyOn(trigger.parentElement!, 'getBoundingClientRect').mockReturnValue({
      x: 300, y: 400, left: 300, top: 400, right: 330, bottom: 430, width: 30, height: 30, toJSON: () => ({}),
    })
    trigger.click()
    await nextTick()
    await nextTick()
    expect(document.querySelector('[data-popover-panel]')).toBeNull()
    expect(document.activeElement).toBe(trigger)
  })

  it('moves through actions with arrow and boundary keys and returns focus on Tab', async () => {
    const { trigger, panel } = await mount()
    const key = (value: string) => document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true }))
    key('ArrowDown')
    expect(document.activeElement).toBe(panel.querySelector('#second'))
    key('ArrowDown')
    expect(document.activeElement).toBe(panel.querySelector('#first'))
    key('End')
    expect(document.activeElement).toBe(panel.querySelector('#second'))
    key('Home')
    expect(document.activeElement).toBe(panel.querySelector('#first'))
    key('Tab')
    await nextTick()
    expect(document.querySelector('[data-popover-panel]')).toBeNull()
    expect(document.activeElement).toBe(trigger)
  })

  it('opens at the last enabled action with ArrowUp and skips disabled actions', async () => {
    const { trigger, panel } = await mount()
    panel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
    await nextTick()
    await nextTick()
    const last = document.querySelector<HTMLButtonElement>('#second')!
    expect(document.activeElement).toBe(last)
    document.querySelector<HTMLButtonElement>('#first')!.disabled = true
    last.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
    expect(document.activeElement).toBe(last)
  })

  it('reveals keyboard targets inside a constrained menu without scrolling the document', async () => {
    const { trigger, panel } = await mount()
    const first = panel.querySelector<HTMLElement>('#first')!
    const last = panel.querySelector<HTMLElement>('#second')!
    const rect = (top: number, height: number): DOMRect => ({
      x: 20, y: top, left: 20, right: 220, top, bottom: top + height, width: 200, height, toJSON: () => ({}),
    })
    Object.defineProperties(panel, {
      clientHeight: { configurable: true, value: 40 },
      clientTop: { configurable: true, value: 0 },
      scrollHeight: { configurable: true, value: 120 },
    })
    vi.spyOn(panel, 'getBoundingClientRect').mockImplementation(() => rect(100, 40))
    vi.spyOn(first, 'getBoundingClientRect').mockImplementation(() => rect(100 - panel.scrollTop, 20))
    vi.spyOn(last, 'getBoundingClientRect').mockImplementation(() => rect(200 - panel.scrollTop, 20))
    const pageScroll = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const scrollY = window.scrollY
    const key = (value: string) => document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true }))
    const visible = (item: HTMLElement) => {
      expect(item.getBoundingClientRect().top).toBeGreaterThanOrEqual(100)
      expect(item.getBoundingClientRect().bottom).toBeLessThanOrEqual(140)
    }
    key('End')
    expect(document.activeElement).toBe(last)
    expect(panel.scrollTop).toBe(80)
    visible(last)
    key('End')
    expect(panel.scrollTop).toBe(80) // already visible: no extra scrolling
    key('Home')
    expect(panel.scrollTop).toBe(0)
    visible(first)
    key('ArrowDown')
    expect(document.activeElement).toBe(last)
    visible(last)
    key('ArrowUp')
    visible(first)
    expect(pageScroll).not.toHaveBeenCalled()
    expect(window.scrollY).toBe(scrollY)
    const restore = vi.spyOn(trigger, 'focus')
    key('Escape')
    await nextTick()
    expect(document.activeElement).toBe(trigger)
    expect(restore).toHaveBeenCalledWith({ preventScroll: true })
    expect(pageScroll).not.toHaveBeenCalled()
  })

  it('coalesces observer and viewport updates and cancels queued positioning when closed', async () => {
    let callback!: ResizeObserverCallback
    const disconnect = vi.fn()
    vi.stubGlobal('ResizeObserver', class {
      constructor(fn: ResizeObserverCallback) { callback = fn }
      observe() {}
      disconnect = disconnect
    })
    const frames = new Map<number, FrameRequestCallback>()
    let sequence = 0
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(fn => { frames.set(++sequence, fn); return sequence })
    vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(id => { frames.delete(id) })
    const { trigger, panel } = await mount()
    const bounds = vi.spyOn(trigger.parentElement!, 'getBoundingClientRect')
    bounds.mockClear()
    callback([], {} as ResizeObserver)
    window.dispatchEvent(new Event('resize'))
    window.dispatchEvent(new Event('scroll'))
    expect(bounds).not.toHaveBeenCalled()
    expect(frames.size).toBe(1)
    const pending = [...frames.values()]
    frames.clear()
    pending.forEach(fn => fn(0))
    expect(bounds).toHaveBeenCalledTimes(1)
    callback([], {} as ResizeObserver)
    panel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(frames.size).toBe(0)
    expect(disconnect).toHaveBeenCalled()
    callback([], {} as ResizeObserver)
    expect(frames.size).toBe(0)
  })

  it('keeps menus inside a native dialog top layer instead of the inert page', async () => {
    const dialog = document.createElement('dialog')
    dialog.setAttribute('open', '')
    document.body.appendChild(dialog)
    const app = createApp({ render: () => h(Popover, {}, {
      trigger: () => h('button', { id: 'dialog-trigger' }, 'Actions'),
      default: () => h('button', { id: 'dialog-action' }, 'Edit'),
    }) })
    apps.push(app)
    app.mount(dialog)
    const trigger = dialog.querySelector<HTMLButtonElement>('#dialog-trigger')!
    vi.spyOn(trigger.parentElement!, 'getBoundingClientRect').mockReturnValue({ left: 20, right: 50, top: 20, bottom: 50, width: 30, height: 30, x: 20, y: 20, toJSON: () => ({}) })
    trigger.click()
    await nextTick()
    await nextTick()
    expect(dialog.querySelector('[data-popover-panel]')).toBeTruthy()
    expect(document.activeElement).toBe(dialog.querySelector('#dialog-action'))
  })

  it('closes on outside click and repositions on resize without duplicate panels', async () => {
    const { trigger, panel } = await mount()
    window.dispatchEvent(new Event('resize'))
    expect(panel.style.visibility).toBe('visible')
    await new Promise((resolve) => setTimeout(resolve, 1)) // VueUse installs outside listeners on the next task
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    document.body.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await nextTick()
    expect(document.querySelectorAll('[role="menu"]')).toHaveLength(0)
    trigger.click()
    await nextTick()
    await nextTick()
    expect(document.querySelectorAll('[role="menu"]')).toHaveLength(1)
  })
})
