<script setup lang="ts">
import { computed, inject, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowDownTrayIcon, ArrowPathIcon, ExclamationTriangleIcon, RssIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { t, uiText } from '../../locales'
import { serviceHealthKey } from './serviceHealth'
import { useDashboard } from './useDashboard'
import MetricSummary from './MetricSummary.vue'

const router = useRouter()
const sharedHealth = inject(serviceHealthKey, undefined)
const { metrics, healthStatus, healthLatency, refreshingHealth, isRefreshingStats, checkHealth, loadStats, refreshAll } = useDashboard(sharedHealth)
const busy = computed(() => isRefreshingStats.value || refreshingHealth.value)

function navigateTo(name: string, query?: Record<string, string>) {
  void router.push({ name, query })
}

onMounted(() => {
  if (!sharedHealth) void checkHealth()
  void loadStats()
})
</script>

<template>
  <section class="csp-workspace space-y-5" data-testid="dashboard-view">
    <PageToolbar :title="t('nav.dashboard')">
      <template #actions>
        <button type="button" class="btn csp-btn-subtle btn-sm" data-testid="refresh-all-btn"
                :disabled="busy" :aria-busy="busy" @click="refreshAll">
          <ArrowPathIcon class="size-4" :class="{ 'animate-spin': busy }" />{{ uiText('刷新概览', 'Refresh overview') }}
        </button>
      </template>
    </PageToolbar>
    <MetricSummary :metrics="metrics" :refreshing="isRefreshingStats" @navigate="navigateTo" />
    <div class="flex flex-wrap gap-2.5">
      <button type="button" class="btn btn-primary" data-testid="overview-publications" @click="navigateTo('publications')">
        <ArrowDownTrayIcon class="size-4" />{{ uiText('预览并导出', 'Preview and export') }}
      </button>
      <button type="button" class="btn csp-btn-subtle" data-testid="overview-unhealthy-nodes" @click="navigateTo('nodes', { health: 'unhealthy' })">
        <ExclamationTriangleIcon class="size-4" />{{ uiText('检查异常节点', 'Review unhealthy nodes') }}
      </button>
      <button type="button" class="btn csp-btn-subtle" data-testid="overview-subscriptions" @click="navigateTo('subscriptions')">
        <RssIcon class="size-4" />{{ uiText('更新订阅来源', 'Update subscriptions') }}
      </button>
    </div>
    <section class="csp-section flex items-center justify-between flex-wrap gap-3 border-t border-[var(--csp-border)]" data-testid="health-telemetry-card">
      <h2 class="csp-section-title">{{ t('dashboard.healthTitle') }}</h2>
      <div class="flex flex-wrap items-center gap-3 text-[13px]">
        <span class="size-2 rounded-full" data-testid="health-status-indicator"
              :class="healthStatus === 'healthy' ? 'bg-success' : healthStatus === 'unhealthy' ? 'bg-error' : 'bg-warning'" />
        <span data-testid="health-status-desc" aria-live="polite">
          {{ healthStatus === 'healthy' ? uiText('服务在线', 'Service online') : healthStatus === 'unhealthy' ? uiText('连接失败', 'Connection failed') : uiText('连接中…', 'Connecting…') }}
        </span>
        <span v-if="healthLatency !== null" data-testid="health-latency" class="tabular-nums">{{ healthLatency }}ms</span>
        <button type="button" class="btn btn-ghost btn-circle" :disabled="refreshingHealth" data-testid="refresh-health-btn"
                :title="t('topbar.refreshHealth')" :aria-label="t('topbar.refreshHealth')" @click="checkHealth">
          <ArrowPathIcon class="size-4" :class="{ 'animate-spin': refreshingHealth }" />
        </button>
      </div>
    </section>
  </section>
</template>
