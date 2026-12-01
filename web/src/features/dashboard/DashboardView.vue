<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowPathIcon, ArrowRightIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { t, uiText } from '../../locales'
import { useDashboard } from './useDashboard'
import QuickActions from './QuickActions.vue'
import MetricSummary from './MetricSummary.vue'

const router = useRouter()
const { metrics, healthStatus, healthLatency, refreshingHealth, isRefreshingStats, checkHealth, loadStats, refreshAll } = useDashboard()
function navigateTo(routeName: string, query?: Record<string, string>) {
  if (router) void router.push({ name: routeName, query })
}
onMounted(() => { void checkHealth(); void loadStats() })
</script>

<template>
  <section class="csp-workspace space-y-5" data-testid="dashboard-view">
    <PageToolbar :title="uiText('概览', 'Overview')" :description="uiText('管理订阅、检查节点，再发布客户端配置。', 'Manage sources, check nodes, then deliver client configurations.')">
      <template #actions>
        <button type="button" class="btn btn-ghost btn-sm gap-2" :disabled="isRefreshingStats || refreshingHealth" :aria-busy="isRefreshingStats || refreshingHealth" data-testid="refresh-all-btn" @click="refreshAll">
          <ArrowPathIcon class="w-4 h-4" :class="{ 'animate-spin': isRefreshingStats || refreshingHealth }" />{{ uiText('重新读取概览', 'Reload overview') }}
        </button>
      </template>
    </PageToolbar>
    <div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1.4fr)_minmax(18rem,1fr)]">
      <section class="min-w-0" aria-labelledby="overview-inventory-title">
        <h2 id="overview-inventory-title" class="csp-section-title">{{ uiText('当前库存', 'Inventory') }}</h2>
        <MetricSummary :metrics="metrics" @navigate="navigateTo" />
      </section>
      <aside class="min-w-0 space-y-5">
        <section class="csp-section space-y-3" aria-labelledby="overview-next-title">
          <h2 id="overview-next-title" class="font-semibold text-sm">{{ uiText('继续处理', 'Next actions') }}</h2>
          <button type="button" data-testid="overview-unhealthy-nodes" class="csp-action-row w-full text-left" @click="navigateTo('nodes', { health: 'unhealthy' })"><span><strong>{{ uiText('检查异常节点', 'Review unhealthy nodes') }}</strong><small>{{ uiText('查看连通性结果，打开节点后重试检测。', 'Inspect connectivity and retry a node check.') }}</small></span><ArrowRightIcon class="w-4 h-4 shrink-0" /></button>
          <button type="button" class="csp-action-row w-full text-left" @click="navigateTo('subscriptions')"><span><strong>{{ uiText('更新订阅来源', 'Update subscriptions') }}</strong><small>{{ uiText('查看各来源最近刷新结果，按需拉取。', 'Review each source’s last refresh before fetching.') }}</small></span><ArrowRightIcon class="w-4 h-4 shrink-0" /></button>
          <button type="button" class="csp-action-row w-full text-left" @click="navigateTo('publications')"><span><strong>{{ uiText('预览并导出', 'Preview and export') }}</strong><small>{{ uiText('选择客户端，检查结果，再下载或发布。', 'Choose a client and review before downloading or publishing.') }}</small></span><ArrowRightIcon class="w-4 h-4 shrink-0" /></button>
        </section>
        <QuickActions @navigate="navigateTo" />
      </aside>
    </div>
    <footer class="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-base-300 pt-3 text-xs text-base-content/70" data-testid="health-telemetry-card">
      <span class="flex items-center gap-2"><span class="w-2 h-2 rounded-full" data-testid="health-status-indicator" :class="healthStatus === 'healthy' ? 'bg-success' : healthStatus === 'unhealthy' ? 'bg-error' : 'bg-warning'" />{{ t('dashboard.healthTitle') }}</span>
      <span data-testid="health-status-desc" aria-live="polite">{{ healthStatus === 'healthy' ? uiText('服务在线', 'Service online') : healthStatus === 'unhealthy' ? uiText('连接失败，请重试', 'Connection failed. Retry.') : uiText('正在连接…', 'Connecting…') }}</span>
      <span v-if="healthStatus === 'healthy' && healthLatency !== null" data-testid="health-latency" class="font-mono">{{ healthLatency }}ms</span>
      <button type="button" class="btn btn-ghost btn-xs" :disabled="refreshingHealth" data-testid="refresh-health-btn" @click="checkHealth">{{ t('dashboard.refreshHealth') }}</button>
      <span class="ml-auto">{{ uiText('概览仅重新读取；订阅刷新与节点检测在对应对象上执行。', 'Reload reads saved data; source fetches and node checks are separate actions.') }}</span>
    </footer>
  </section>
</template>
