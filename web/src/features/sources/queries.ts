import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'

export function useSourceSummary() {
  const { api, session } = useServices()
  return useQuery({
    queryKey: ['sources', 'summary', session.epoch], enabled: session.canRead,
    queryFn: async ({ signal }) => {
      const result = await api.get<{ total: number }>('/api/v1/subscriptions', { signal, params: { page: 1, page_size: 1 } })
      if (!Number.isSafeInteger(result?.total) || result.total < 0) throw new ApiError(200, 'invalid_response')
      return { total: result.total }
    },
  })
}
