<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
const props = defineProps<{ id: string; path: string; to: string; params?: Record<string, string | number | boolean> }>()
const { t } = useI18n()
const { api, session } = useServices()
const { data, isPending, isFetching, error, refetch } = useQuery({
  queryKey: ['overview', 'total', props.id, props.params, session.epoch], enabled: session.canRead,
  queryFn: async ({ signal }) => {
    const result = await api.get<{ total?: unknown }>(props.path, { signal, params: { page: 1, page_size: 1, ...props.params } })
    if (typeof result?.total !== 'number' || !Number.isSafeInteger(result.total) || result.total < 0) throw new ApiError(200, 'invalid_response')
    // A summary never retains the private full list returned alongside the total.
    return { total: result.total }
  },
})
</script>
<template>
  <div class="overview-metric"><div class="section-heading"><h3><RouterLink :to="to">{{ t(`overviewDesk.${id}`) }}</RouterLink></h3><UiButton :aria-label="`${t('common.refresh')} · ${t(`overviewDesk.${id}`)}`" :busy="isFetching" @click="refetch()">{{ t('common.refresh') }}</UiButton></div>
    <QueryState :pending="isPending" :fetching="isFetching" :error="error" :has-data="data !== undefined" @retry="refetch()"><p class="metric-total">{{ data?.total }}</p></QueryState>
  </div>
</template>
<style scoped>
.overview-metric{padding-block:var(--space-4);border-bottom:1px solid var(--line)}.metric-total{font-variant-numeric:tabular-nums;font-size:1.25rem;font-weight:600}.overview-metric h3{font-size:1rem}
</style>
