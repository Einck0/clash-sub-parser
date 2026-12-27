import { onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { api, errorText, type Query } from '@/api/client'

export interface Page<T> { items: T[]; total: number; page: number; page_size: number }

export function latest<T>(read: (signal: AbortSignal) => Promise<T>, accept: (value:T) => void, fail: (error:unknown) => void) {
  let pending: AbortController | undefined
  function stop() { pending?.abort() }
  async function run() {
    stop()
    const request = new AbortController()
    pending = request
    try {
      const value = await read(request.signal)
      if (!request.signal.aborted) accept(value)
    } catch (error) {
      if (!request.signal.aborted) fail(error)
    }
  }
  return { run, stop }
}

// Polls never interrupt an interactive request or clear the last confirmed snapshot.
export function useRead<T>(read: (signal: AbortSignal) => Promise<T>, poll?: () => boolean, period?: (data:T|undefined) => number) {
  const data = shallowRef<T>()
  const error = ref('')
  const busy = ref(false)
  let pending = false
  let timer: number | undefined
  let stopped = false
  const request = latest(read, value => {
    pending = busy.value = false
    data.value = value
    error.value = ''
  }, cause => {
    pending = busy.value = false
    error.value = errorText(cause)
  })
  function schedule() {
    if (!poll || stopped || document.hidden || pending) return
    window.clearTimeout(timer)
    timer = window.setTimeout(pollNow, error.value ? 2000 : period?.(data.value) ?? 5000)
  }
  function pollNow() {
    window.clearTimeout(timer)
    if (document.hidden || pending || stopped) return
    if (!poll?.()) { schedule(); return }
    pending = true
    void request.run().finally(schedule)
  }
  function refresh() {
    window.clearTimeout(timer)
    pending = busy.value = true
    return request.run().finally(schedule)
  }
  onMounted(() => {
    void refresh()
    if (poll) document.addEventListener('visibilitychange',pollNow)
  })
  onBeforeUnmount(() => {
    stopped = true
    request.stop()
    document.removeEventListener('visibilitychange',pollNow)
    window.clearTimeout(timer)
  })
  return { data, busy, error, refresh, isPending: () => pending }
}

// A paginated endpoint is not a complete collection until every page agrees.
export async function complete<T>(path: string, signal: AbortSignal, key: (item:T) => string, params: Query = {}) {
  const result = new Map<string, T>()
  let total = 0
  for (let page = 1; ; page++) {
    const batch = await api.get<Page<T>>(path, { params: { ...params, page, page_size: 100 }, signal })
    signal.throwIfAborted()
    if (page === 1) total = batch.total
    if (total !== batch.total || batch.page !== page || batch.items.length !== Math.min(100, total - result.size)) throw Error('collection_changed')
    for (const item of batch.items) {
      const id = key(item)
      if (!id || result.has(id)) throw Error('collection_changed')
      result.set(id, item)
    }
    if (result.size === total) return [...result.values()]
  }
}
