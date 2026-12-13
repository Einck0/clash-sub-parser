import { nextTick, onScopeDispose, onUpdated, watch, type Ref } from 'vue'

type WindowListGeometry = {
  scrollMargin: number
  scrollOffset: number | null
  rows: ReadonlyArray<{ index: number; start: number; size: number }>
}

/** Keep a retained list's reading position while a read changes its surrounding layout. */
export function useWindowListReadingAnchor(
  canvas: Ref<HTMLElement | null>,
  layout: Ref<HTMLElement | null>,
  loading: Ref<boolean>,
  getKeys: () => string[],
  getGeometry: () => WindowListGeometry,
) {
  let anchor: { element: HTMLElement; top: number; width: number; keys: string[] } | undefined
  let frame: number | undefined
  let observer: ResizeObserver | undefined
  let stopped = false
  let generation = 0
  let revision = 0
  const observedRows = new Set<HTMLElement>()
  const observedSizes = new Map<HTMLElement, number>()

  function cancel() {
    generation++
    anchor = undefined
    if (frame !== undefined) window.cancelAnimationFrame(frame)
    frame = undefined
  }

  function restore() {
    if (!anchor || !canvas.value) return
    const keys = getKeys()
    if (!anchor.element.isConnected || !canvas.value.contains(anchor.element) ||
        canvas.value.getBoundingClientRect().width !== anchor.width ||
        keys.length !== anchor.keys.length || keys.some((key, index) => key !== anchor!.keys[index])) {
      cancel()
      return
    }
    // Use the actual screen delta: native anchoring and the virtualizer may
    // already have compensated some or all of the origin/row-size movement.
    const delta = anchor.element.getBoundingClientRect().top - anchor.top
    if (Math.abs(delta) > 0.5) window.scrollBy({ top: delta, behavior: 'instant' })
  }

  function isMeasured() {
    const list = canvas.value
    if (!list) return false
    const geometry = getGeometry()
    const bounds = list.getBoundingClientRect()
    const aligned = (a: number, b: number) => Math.abs(a - b) <= 0.5
    if (geometry.scrollOffset === null || !aligned(geometry.scrollOffset, window.scrollY) ||
        !aligned(geometry.scrollMargin, bounds.top + window.scrollY)) return false
    const rows = Array.from(list.querySelectorAll<HTMLElement>('[data-index]'))
    return rows.length > 0 && rows.length === geometry.rows.length && rows.every(element => {
      const measured = geometry.rows.find(row => row.index === Number(element.dataset.index))
      const rowBounds = element.getBoundingClientRect()
      return measured && aligned(measured.size, Math.round(rowBounds.height)) &&
        observedSizes.get(element) === Math.round(rowBounds.height) &&
        aligned(measured.start, rowBounds.top + window.scrollY)
    })
  }

  function schedule() {
    if (stopped || !anchor) return
    revision++
    if (frame !== undefined) return
    const current = generation
    frame = window.requestAnimationFrame(async () => {
      await nextTick()
      if (stopped || current !== generation) return
      frame = window.requestAnimationFrame(async () => {
        const comparing = revision
        restore()
        await nextTick()
        if (stopped || current !== generation) return
        frame = undefined
        // API completion is not layout completion. The default TanStack
        // ref path can still return cached heights until a later RO frame.
        // Keep the snapshot until origin, row sizes/transforms and the scroll
        // read-back agree, including updates merged while this work was queued.
        if (revision !== comparing) schedule()
        else if (!loading.value && isMeasured()) cancel()
        // Otherwise wait for actual row/layout/scroll delivery, not a timer.
      })
    })
  }

  function observeRows() {
    const rows = new Set(canvas.value?.querySelectorAll<HTMLElement>('[data-index]'))
    observedRows.forEach(row => {
      if (!rows.has(row)) {
        observer?.unobserve(row)
        observedRows.delete(row)
        observedSizes.delete(row)
      }
    })
    rows.forEach(row => {
      if (!observedRows.has(row)) { observer?.observe(row); observedRows.add(row) }
    })
  }

  watch(loading, (pending) => {
    if (!pending) {
      schedule()
      return
    }
    if (!canvas.value) return
    cancel()
    const bounds = canvas.value.getBoundingClientRect()
    if (bounds.top >= 0 || bounds.width <= 0) return
    const rows = Array.from(canvas.value.querySelectorAll<HTMLElement>('[data-index]'))
    const inset = Number.parseFloat(window.getComputedStyle(document.documentElement).scrollPaddingTop) || 0
    const element = rows.find(row => row.getBoundingClientRect().top >= inset)
      ?? rows.find(row => row.getBoundingClientRect().bottom > inset)
    if (!element) return
    anchor = { element, top: element.getBoundingClientRect().top, width: bounds.width, keys: getKeys() }
    schedule()
  }, { flush: 'pre' })

  watch([canvas, layout], ([list, context]) => {
    cancel()
    observer?.disconnect()
    observedRows.clear()
    observedSizes.clear()
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(entries => {
        entries.forEach(entry => {
          if (entry.target instanceof HTMLElement && entry.target.hasAttribute('data-index')) {
            const box = entry.borderBoxSize?.[0]
            observedSizes.set(entry.target, Math.round(box?.blockSize ?? entry.target.getBoundingClientRect().height))
          }
        })
        schedule()
      })
      if (list) observer.observe(list)
      if (context && context !== list) observer.observe(context)
      observeRows()
    }
  }, { flush: 'post' })
  onUpdated(() => { observeRows(); schedule() })
  window.addEventListener('scroll', schedule, { passive: true })

  // A new gesture or focus destination owns the viewport from then on. Reads
  // never restore an old snapshot over the user's deliberate navigation.
  const events = ['wheel', 'touchmove', 'pointerdown', 'keydown', 'focusin'] as const
  events.forEach(event => window.addEventListener(event, cancel, { capture: true, passive: true }))
  onScopeDispose(() => {
    stopped = true
    cancel()
    observer?.disconnect()
    observedRows.clear()
    observedSizes.clear()
    window.removeEventListener('scroll', schedule)
    events.forEach(event => window.removeEventListener(event, cancel, true))
  })
}
