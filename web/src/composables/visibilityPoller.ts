/** Completion-driven polling: never overlap reads or poll hidden pages. */
export function createVisibilityPoller(refresh: () => Promise<unknown>, interval: () => number) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let running = false
  let active = false
  const visible = () => typeof document === 'undefined' || document.visibilityState !== 'hidden'

  function clear() {
    if (timer !== undefined) clearTimeout(timer)
    timer = undefined
  }

  function schedule() {
    clear()
    if (active && visible()) timer = setTimeout(() => { void tick() }, interval())
  }

  async function tick() {
    clear()
    if (!active || running || !visible()) return
    running = true
    try {
      await refresh()
    } catch {
      // The read owner reports failures and retains its last successful state.
    } finally {
      running = false
      schedule()
    }
  }

  function visibilityChanged() {
    clear()
    if (visible()) void tick()
  }

  function start() {
    if (active) return
    active = true
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visibilityChanged)
    schedule()
  }

  function stop() {
    active = false
    clear()
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visibilityChanged)
  }

  return { start, stop }
}
