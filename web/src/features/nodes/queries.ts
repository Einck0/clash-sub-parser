import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'

export function useNodeSummary() {
  const { api, session } = useServices()
  return useQuery({
    queryKey: ['nodes', 'summary', 'enabled_subscriptions', session.epoch], enabled: session.canRead,
    queryFn: async ({ signal }) => {
      const result = await api.get<{ total: number }>('/api/v1/nodes', { signal, params: { page: 1, page_size: 1, scope: 'enabled_subscriptions' } })
      if (!Number.isSafeInteger(result?.total) || result.total < 0) throw new ApiError(200, 'invalid_response')
      return { total: result.total }
    },
  })
}
