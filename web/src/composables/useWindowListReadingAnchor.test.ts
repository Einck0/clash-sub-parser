// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { computed, createApp, h, nextTick, ref } from 'vue'
import { useWindowVirtualizer, windowScroll } from '@tanstack/vue-virtual'
import { useWindowListGeometry } from './useWindowListGeometry'
import { useWindowListReadingAnchor } from './useWindowListReadingAnchor'

function rect(top: number, height: number, width = 900): DOMRect {
  return { x: 0, y: top, left: 0, right: width, top, bottom: top + height, width, height, toJSON: () => ({}) }
}

describe('retained window list reading anchor', () => {
  let app: ReturnType<typeof createApp> | undefined
  afterEach(() => {
    app?.unmount()
    app = undefined
    document.body.innerHTML = ''
    document.documentElement.style.scrollPaddingTop = ''
    Reflect.deleteProperty(document.documentElement, 'scrollHeight')
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  async function mountList() {
    const frames = new Map<number, FrameRequestCallback>()
    let sequence = 0
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(callback => { frames.set(++sequence, callback); return sequence })
    vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(id => { frames.delete(id) })
    const observers: Array<{ callback: ResizeObserverCallback; elements: Set<Element> }> = []
    vi.stubGlobal('ResizeObserver', class {
      record: typeof observers[number]
      constructor(callback: ResizeObserverCallback) { this.record = { callback, elements: new Set() }; observers.push(this.record) }
      observe(element: Element) { this.record.elements.add(element) }
      unobserve(element: Element) { this.record.elements.delete(element) }
      disconnect() { this.record.elements.clear() }
    })
    const loading = ref(false), failed = ref(false), unconfirmed = ref(false)
    const keys = ref(Array.from({ length: 50 }, (_, index) => `node-${50 + index}`))
    const canvas = ref<HTMLElement | null>(null), layout = ref<HTMLElement | null>(null)
    const canvasWidth = ref(900)
    let offset = 1689
    vi.stubGlobal('scrollY', offset)
    Object.defineProperty(document.documentElement, 'scrollHeight', { configurable: true, value: 12000 })
    document.documentElement.style.scrollPaddingTop = '80px'
    const move = (top: number) => {
      offset = top
      vi.stubGlobal('scrollY', offset)
      // Browsers deliver scroll after the synchronous TanStack adjustment.
      queueMicrotask(() => window.dispatchEvent(new Event('scroll')))
    }
    const scrollBy = vi.fn((optionsOrX: ScrollToOptions | number = {}, y?: number) => {
      move(offset + (typeof optionsOrX === 'number' ? y ?? 0 : optionsOrX.top ?? 0))
    })
    vi.spyOn(window, 'scrollBy').mockImplementation(scrollBy)
    vi.spyOn(window, 'scrollTo').mockImplementation((optionsOrX: ScrollToOptions | number = {}, y?: number) => {
      move(typeof optionsOrX === 'number' ? y ?? 0 : optionsOrX.top ?? 0)
    })
    const host = document.createElement('div')
    document.body.append(host)
    let virtualizer!: ReturnType<typeof useWindowVirtualizer>
    const origin = () => 208 + (host.querySelector('[role="alert"]') ? 191 : 0)
    const rowHeight = (element: HTMLElement) => Number(element.dataset.height ?? 89)
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.hasAttribute('data-index') ? rowHeight(this) : 5000
    })
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.hasAttribute('data-canvas')) return rect(origin() - offset, virtualizer?.value.getTotalSize() ?? 4450, canvasWidth.value)
      if (this.hasAttribute('data-index')) {
        const translated = Number(this.style.transform.match(/translateY\(([-\d.]+)px\)/)?.[1] ?? 0)
        return rect(origin() + translated - offset, rowHeight(this), canvasWidth.value)
      }
      return rect(0, 5000, canvasWidth.value)
    })
    app = createApp({
      setup() {
        const geometry = useWindowListGeometry(canvas, layout)
        virtualizer = useWindowVirtualizer(computed(() => ({
          count: keys.value.length,
          getItemKey: (index: number) => keys.value[index]!,
          estimateSize: () => 64,
          initialRect: { width: 900, height: 900 },
          overscan: 4,
          scrollMargin: geometry.scrollMargin.value,
          useAnimationFrameWithResizeObserver: true,
          scrollToFn: windowScroll,
        })))
        useWindowListReadingAnchor(canvas, layout, loading, () => [...keys.value], () => ({
          scrollMargin: geometry.scrollMargin.value,
          scrollOffset: virtualizer.value.scrollOffset,
          rows: virtualizer.value.getVirtualItems(),
        }))
        return () => h('section', { ref: layout }, [
          failed.value ? h('div', { role: 'alert' }, 'Retained data; retry') : null,
          h('div', { ref: canvas, 'data-canvas': '', style: { height: `${virtualizer.value.getTotalSize()}px` } },
            virtualizer.value.getVirtualItems().map(row => h('div', {
              key: String(row.key),
              ref: element => { if (element instanceof HTMLElement) virtualizer.value.measureElement(element) },
              'data-index': row.index,
              'data-key': row.key,
              'data-height': unconfirmed.value ? 101 : 89,
              style: { transform: `translateY(${row.start - geometry.scrollMargin.value}px)` },
            }, String(row.key)))),
          h('p', String(loading.value)),
        ])
      },
    })
    app.mount(host)
    const delivered = new Map<typeof observers[number], Map<Element, number>>()
    function notifyObservers(reverse = false, changedOnly = false) {
      const records = reverse ? [...observers].reverse() : observers
      records.forEach(record => {
        let previous = delivered.get(record)
        if (!previous) { previous = new Map(); delivered.set(record, previous) }
        const entries = [...record.elements].flatMap(target => {
          const height = rowHeight(target as HTMLElement)
          if (changedOnly && previous!.get(target) === height) return []
          previous!.set(target, height)
          return [{ target, borderBoxSize: [{ blockSize: height, inlineSize: canvasWidth.value }] } as unknown as ResizeObserverEntry]
        })
        if (entries.length) record.callback(entries, {} as ResizeObserver)
      })
    }
    async function flushFrame() {
      const pending = [...frames.entries()]
      for (const [id, callback] of pending) {
        if (!frames.delete(id)) continue
        callback(0)
        await nextTick() // browser microtasks also run between individual rAF callbacks
      }
    }
    async function flushFirstCallback() {
      const [id, callback] = frames.entries().next().value!
      frames.delete(id)
      callback(0)
      await nextTick()
    }
    async function settle(reverse = false, deliver = true) {
      await nextTick()
      if (deliver) notifyObservers(reverse)
      // This bounds the fixture drain, not the product's settlement contract.
      for (let round = 0; round < 20; round++) {
        await flushFrame()
        notifyObservers(reverse, true) // initial entries for newly rendered rows
        if (!frames.size) break
      }
      expect(frames.size).toBe(0)
    }
    await settle()
    scrollBy.mockClear()
    const reading = () => [...host.querySelectorAll<HTMLElement>('[data-index]')].find(row => row.getBoundingClientRect().top >= 80)!
    return { host, loading, failed, unconfirmed, keys, canvasWidth, frames, scrollBy, settle, reading, notifyObservers, flushFrame, flushFirstCallback, virtualizer }
  }

  it.each([false, true])('preserves the reading row through failed GET and successful retry with observer order reversed=%s', async reverse => {
    const list = await mountList()
    const row = list.reading()
    const key = row.dataset.key
    const top = row.getBoundingClientRect().top
    list.loading.value = true
    list.unconfirmed.value = true // admission remains fail-closed; row sizes can change
    await list.settle(reverse)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    list.loading.value = false
    list.failed.value = true // error block moves the list origin
    await list.settle(reverse)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    expect(list.host.querySelector('[role="alert"]')).not.toBeNull()
    list.loading.value = true
    await list.settle(reverse)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    list.loading.value = false
    list.failed.value = false
    list.unconfirmed.value = false
    await list.settle(reverse)
    expect(list.host.querySelector(`[data-key="${key}"]`)).toBe(row)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    const writes = list.scrollBy.mock.calls.length
    await list.settle(reverse)
    expect(list.scrollBy).toHaveBeenCalledTimes(writes)
  })

  it.each([false, true])('keeps the retry snapshot when default row RO arrives after frame A, reversed=%s', async reverse => {
    const list = await mountList()
    const row = list.reading()
    const key = row.dataset.key
    const top = row.getBoundingClientRect().top
    list.loading.value = true
    list.unconfirmed.value = true
    await list.settle(reverse)
    list.failed.value = true
    list.loading.value = false
    await list.settle(reverse)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    list.loading.value = true
    await list.settle(reverse)

    list.failed.value = false
    list.unconfirmed.value = false
    list.loading.value = false
    await nextTick()
    const instance = list.virtualizer.value
    // Same default as Nodes: repeated ref calls see the old cached size;
    // only a real RO entry supplies the new height before its own rAF commit.
    expect(row.getBoundingClientRect().height).toBe(89)
    expect(instance.options.measureElement(row, undefined, instance)).toBe(101)
    const entry = { target: row, borderBoxSize: [{ blockSize: 89, inlineSize: 900 }] } as unknown as ResizeObserverEntry
    expect(instance.options.measureElement(row, entry, instance)).toBe(89)
    await list.flushFrame() // A queues B; no RO for this render has been delivered
    expect(list.frames.size).toBeGreaterThan(0)
    list.notifyObservers(reverse) // now queue G/C behind the already queued B
    await list.flushFirstCallback() // B must not release the snapshot
    expect(instance.itemSizeCache.get(key!)).toBe(101)
    const [optionsOrX, y] = list.scrollBy.mock.calls.at(-1) ?? []
    expect(typeof optionsOrX === 'number' ? y : optionsOrX?.top).toBeLessThan(0)
    expect(instance.scrollDirection).toBe('backward')
    await list.settle(reverse, false) // actual default measurement G/C, Vue commit, residual comparison
    expect(instance.itemSizeCache.get(key!)).toBe(89)
    expect(list.host.querySelector(`[data-key="${key}"]`)).toBe(row)
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    const writes = list.scrollBy.mock.calls.length
    await list.settle(reverse)
    expect(list.scrollBy).toHaveBeenCalledTimes(writes)

    // A finished read releases its snapshot. Later unrelated row content does
    // not resurrect it, even though the same row observer still delivers.
    list.unconfirmed.value = true
    await list.settle(reverse)
    expect(list.scrollBy).toHaveBeenCalledTimes(writes)
  })

  it('does not double-compensate origin movement already handled by native anchoring', async () => {
    const list = await mountList()
    const row = list.reading()
    const top = row.getBoundingClientRect().top
    list.loading.value = true
    await list.settle()
    list.failed.value = true
    window.scrollTo({ top: window.scrollY + 191 })
    await list.settle()
    expect(row.getBoundingClientRect().top).toBeCloseTo(top, 1)
    expect(list.scrollBy).not.toHaveBeenCalled()
  })

  it.each(['wheel', 'touchmove', 'pointerdown', 'keydown', 'focusin'])('yields the viewport to a deliberate %s during a read', async event => {
    const list = await mountList()
    list.loading.value = true
    await nextTick()
    window.dispatchEvent(new Event(event))
    list.failed.value = true
    await list.settle()
    expect(list.scrollBy).not.toHaveBeenCalled()
  })

  it('does not restore across new page keys, width changes, or a disposed scope', async () => {
    const list = await mountList()
    list.loading.value = true
    await nextTick()
    list.keys.value = list.keys.value.map(key => `${key}-next-page`)
    list.failed.value = true
    await list.settle()
    expect(list.scrollBy).not.toHaveBeenCalled()
    list.loading.value = false
    await nextTick()
    list.loading.value = true
    await nextTick()
    list.canvasWidth.value = 700
    list.failed.value = false
    await list.settle()
    expect(list.scrollBy).not.toHaveBeenCalled()
    list.loading.value = false
    await nextTick()
    list.loading.value = true
    await nextTick()
    expect(list.frames.size).toBeGreaterThan(0)
    app!.unmount()
    app = undefined
    expect(list.frames.size).toBe(0)
    list.notifyObservers()
    expect(list.frames.size).toBe(0)
  })
})
