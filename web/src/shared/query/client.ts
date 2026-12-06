import { QueryClient } from '@tanstack/vue-query'
import { ApiError } from '../api/transport'

export function createQueryClient() {
  return new QueryClient({ defaultOptions: {
    queries: {
      staleTime: 30_000, gcTime: 5 * 60_000,
      refetchOnWindowFocus: false, refetchOnReconnect: false,
      refetchInterval: false, refetchIntervalInBackground: false,
      retry: (count, error) => count < 1 && error instanceof ApiError && (error.status === 0 || error.status >= 500),
      retryDelay: 500,
    },
    mutations: { retry: false },
  } })
}

// Coalesce a tab becoming visible and the corresponding online event. Only observed
// queries are revalidated; this is not background polling or a second data store.
export function bindQueryRecovery(client: QueryClient, canRead: () => boolean): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined
  const recover = () => {
    if (document.visibilityState === 'hidden' || !canRead() || timer) return
    timer = setTimeout(() => {
      timer = undefined
      if (document.visibilityState !== 'hidden' && canRead()) void client.invalidateQueries({ type: 'active' })
    }, 100)
  }
  document.addEventListener('visibilitychange', recover)
  window.addEventListener('online', recover)
  return () => {
    if (timer) clearTimeout(timer)
    document.removeEventListener('visibilitychange', recover)
    window.removeEventListener('online', recover)
  }
}
