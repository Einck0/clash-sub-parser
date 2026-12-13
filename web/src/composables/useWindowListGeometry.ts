import { onMounted, onScopeDispose, ref, watch, type Ref } from 'vue'

/** Track the row canvas, including movement caused by controls above it. */
export function useWindowListGeometry(canvas: Ref<HTMLElement | null>, layout: Ref<HTMLElement | null>) {
  const width = ref(0)
  const scrollMargin = ref(0)
  let frame: number | undefined
  let observer: ResizeObserver | undefined
  let stopped = false

  function schedule() {
    if (stopped || frame !== undefined) return
    // Reading after resize delivery avoids writing virtual measurements in the
    // observer's own layout cycle. Only changed geometry invalidates consumers.
    frame = window.requestAnimationFrame(() => {
      frame = undefined
      if (!canvas.value) return
      const bounds = canvas.value.getBoundingClientRect()
      width.value = bounds.width
      scrollMargin.value = Math.max(0, bounds.top + window.scrollY)
    })
  }

  const stop = watch([canvas, layout], ([list, context]) => {
    observer?.disconnect()
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(schedule)
      if (list) observer.observe(list)
      if (context && context !== list) observer.observe(context)
    }
    schedule()
  }, { flush: 'post' })

  onMounted(() => {
    window.addEventListener('resize', schedule)
    schedule()
  })
  onScopeDispose(() => {
    stopped = true
    stop()
    observer?.disconnect()
    window.removeEventListener('resize', schedule)
    if (frame !== undefined) window.cancelAnimationFrame(frame)
  })

  return { width, scrollMargin }
}
