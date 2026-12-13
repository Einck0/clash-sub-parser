// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { useWindowListGeometry } from './useWindowListGeometry'

describe('window list geometry', () => {
  let app: ReturnType<typeof createApp> | undefined
  afterEach(() => {
    app?.unmount()
    app = undefined
    document.body.innerHTML = ''
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('measures the row canvas after upstream movement, batches resize delivery, and cancels on disposal', async () => {
    const frames = new Map<number, FrameRequestCallback>()
    let frameId = 0
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(callback => {
      frames.set(++frameId, callback)
      return frameId
    })
    vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(id => { frames.delete(id) })
    let resize!: ResizeObserverCallback
    const observe = vi.fn(), disconnect = vi.fn()
    vi.stubGlobal('ResizeObserver', class {
      constructor(callback: ResizeObserverCallback) { resize = callback }
      observe = observe
      disconnect = disconnect
    })
    function flushFrame() {
      const pending = [...frames.values()]
      frames.clear()
      pending.forEach(callback => callback(0))
    }
    const canvas = ref<HTMLElement | null>(null), workspace = ref<HTMLElement | null>(null)
    let geometry!: ReturnType<typeof useWindowListGeometry>
    const host = document.createElement('div')
    document.body.append(host)
    app = createApp({
      setup() {
        geometry = useWindowListGeometry(canvas, workspace)
        return () => h('section', { ref: workspace }, [h('header', 'Filters'), h('div', { ref: canvas })])
      },
    })
    app.mount(host)
    await nextTick()
    let top = 240, width = 900
    const bounds = vi.spyOn(canvas.value!, 'getBoundingClientRect').mockImplementation(() => ({
      x: 0, y: top, left: 0, top, right: width, bottom: top + 400, width, height: 400, toJSON: () => ({}),
    }))
    vi.stubGlobal('scrollY', 600)
    flushFrame()
    expect(geometry.width.value).toBe(900)
    expect(geometry.scrollMargin.value).toBe(840)
    expect(observe).toHaveBeenCalledWith(canvas.value)
    expect(observe).toHaveBeenCalledWith(workspace.value)

    top += 80 // an expanded toolbar moves the canvas but does not resize it
    resize([], {} as ResizeObserver)
    resize([], {} as ResizeObserver)
    expect(frames.size).toBe(1)
    expect(bounds).toHaveBeenCalledTimes(1)
    flushFrame()
    expect(geometry.scrollMargin.value).toBe(920)
    expect(geometry.width.value).toBe(900)

    width = 1044 // explicit sidebar collapse has one final layout
    window.dispatchEvent(new Event('resize'))
    flushFrame()
    expect(geometry.width.value).toBe(1044)
    resize([], {} as ResizeObserver)
    expect(frames.size).toBe(1)
    app.unmount()
    app = undefined
    expect(frames.size).toBe(0)
    expect(disconnect).toHaveBeenCalled()
    resize([], {} as ResizeObserver)
    expect(frames.size).toBe(0)
  })
})
