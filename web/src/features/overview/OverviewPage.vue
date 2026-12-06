<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useQuery } from '@tanstack/vue-query'
import { ArrowRightIcon } from '@heroicons/vue/24/outline'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import MetricSummary from './MetricSummary.vue'
const { t } = useI18n()
const { api, session } = useServices()
const { data, isPending, isFetching, error, refetch } = useQuery({
  queryKey: ['overview', 'health', session.epoch], enabled: session.canRead,
  queryFn: async ({ signal }) => {
    const result = await api.get<{ status: string } | null>('/healthz', { signal })
    if (result?.status !== 'ok') throw new ApiError(200, 'invalid_response')
    return { reachable: true }
  },
})
const readiness = useQuery({
  queryKey: ['overview', 'readiness', session.epoch], enabled: session.canRead,
  queryFn: async ({ signal }) => {
    const result = await api.get<{ ready?: boolean }>('/readyz', { signal })
    if (result?.ready !== true) throw new ApiError(200, 'invalid_response')
    return { ready: true }
  },
})
const metrics = [
  { id: 'sources', path: '/api/v1/subscriptions', to: '/sources', params: {} },
  { id: 'nodes', path: '/api/v1/nodes', to: '/nodes', params: { scope: 'enabled_subscriptions' } },
  { id: 'activeNodes', path: '/api/v1/nodes', to: '/nodes', params: { scope: 'enabled_subscriptions', active_only: true } },
  { id: 'groups', path: '/api/v1/policies/groups', to: '/groups', params: {} },
  { id: 'rules', path: '/api/v1/policies/rules', to: '/rules', params: {} },
] satisfies { id: string; path: string; to: string; params: Record<string, string | boolean> }[]
const flow = [{ route: 'sources', step: 'sourceStep' }, { route: 'nodes', step: 'nodeStep' }, { route: 'groups', step: 'groupStep' }, { route: 'exports', step: 'exportStep' }]
const states = [{ title: 'savedFacts', note: 'factsNote' }, { title: 'activity', note: 'activityNote' }, { title: 'confirmation', note: 'confirmationNote' }, { title: 'draft', note: 'draftNote' }]
</script>
<template>
  <WorkspacePage :description="t('overview.intro')">
    <section class="flow-section"><h2>{{ t('overview.flow') }}</h2><ol class="workflow-links"><li v-for="step in flow" :key="step.route"><RouterLink :to="`/${step.route}`"><strong>{{ t(`nav.${step.route}`) }}</strong><span>{{ t(`overview.${step.step}`) }}</span><ArrowRightIcon aria-hidden="true" /></RouterLink></li></ol></section>
    <section class="summary-strip"><div class="section-heading"><h2>{{ t('overview.service') }}</h2><UiButton :busy="isFetching" @click="refetch()">{{ t('common.refresh') }}</UiButton></div><p class="muted">{{ t('overview.serviceNote') }}</p>
      <QueryState :pending="isPending" :fetching="isFetching" :error="error" :has-data="!!data" @retry="refetch()"><p class="health-fact">{{ t('overview.healthy') }}</p></QueryState>
    </section>
    <section><h2>{{ t('overviewDesk.summary') }}</h2><p class="muted">{{ t('overviewDesk.note') }}</p><MetricSummary v-for="metric in metrics" :key="metric.id" v-bind="metric" /></section>
    <section class="summary-strip"><div class="section-heading"><h2>{{ t('overviewDesk.readiness') }}</h2><UiButton :busy="readiness.isFetching.value" @click="readiness.refetch()">{{ t('common.refresh') }}</UiButton></div><p class="muted">{{ t('overviewDesk.readinessNote') }}</p><QueryState :pending="readiness.isPending.value" :fetching="readiness.isFetching.value" :error="readiness.error.value" :has-data="!!readiness.data.value" @retry="readiness.refetch()"><p>{{ t('overviewDesk.ready') }}</p></QueryState></section>
    <section><h2>{{ t('overview.model') }}</h2><dl class="definition-list"><div v-for="state in states" :key="state.title"><dt>{{ t(`common.${state.title}`) }}</dt><dd>{{ t(`common.${state.note}`) }}</dd></div></dl></section>
  </WorkspacePage>
</template>
