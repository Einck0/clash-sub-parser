<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowPathIcon, ArrowRightIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { t, uiText } from '../../locales'
import { useDashboard } from './useDashboard'
import MetricSummary from './MetricSummary.vue'

const router = useRouter()
const { metrics, healthStatus, healthLatency, refreshingHealth, isRefreshingStats, checkHealth, loadStats, refreshAll } = useDashboard()
function navigateTo(routeName: string, query?: Record<string, string>) {
  if (router) void router.push({ name: routeName, query })
}
onMounted(() => { void checkHealth(); void loadStats() })
</script>

<template>
  <section class="csp-workspace space-y-4" data-testid="dashboard-view">
    <PageToolbar :title="uiText('概览', 'Overview')">
      <template #actions>
        <button
          type="button"
          class="btn csp-btn-subtle btn-xs sm:btn-sm gap-1.5"
          :disabled="isRefreshingStats || refreshingHealth"
          :aria-busy="isRefreshingStats || refreshingHealth"
          data-testid="refresh-all-btn"
          @click="refreshAll"
        >
          <ArrowPathIcon class="w-3.5 h-3.5" :class="{ 'animate-spin': isRefreshingStats || refreshingHealth }" />
          {{ uiText('重新读取概览', 'Reload overview') }}
        </button>
      </template>
    </PageToolbar>

    <!-- Compact 4-tile telemetry strip above the fold -->
    <section class="min-w-0 space-y-2" aria-labelledby="overview-inventory-title">
      <h2 id="overview-inventory-title" class="text-[11px] font-medium uppercase tracking-[0.06em] text-base-content/55">
        {{ uiText('当前库存', 'Inventory') }}
      </h2>
      <MetricSummary :metrics="metrics" @navigate="navigateTo" />
    </section>

    <!-- Operational Next Actions & Service Status -->
    <div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1.5fr)_minmax(17rem,1fr)]">
      <section class="min-w-0 space-y-2" aria-labelledby="overview-next-title">
        <h2 id="overview-next-title" class="text-[11px] font-medium uppercase tracking-[0.06em] text-base-content/55">
          {{ uiText('继续处理', 'Next actions') }}
        </h2>
        <div class="csp-data-surface">
          <button
            type="button"
            data-testid="overview-unhealthy-nodes"
            class="csp-action-row w-full text-left"
            @click="navigateTo('nodes', { health: 'unhealthy' })"
          >
            <span class="min-w-0 flex-1">
              <strong>{{ uiText('检查异常节点', 'Review unhealthy nodes') }}</strong>
              <small>{{ uiText('查看连通性结果，打开节点后重试检测。', 'Inspect connectivity and retry a node check.') }}</small>
            </span>
            <ArrowRightIcon class="w-4 h-4 shrink-0 text-base-content/50" />
          </button>
          <button
            type="button"
            data-testid="overview-subscriptions"
            class="csp-action-row w-full text-left"
            @click="navigateTo('subscriptions')"
          >
            <span class="min-w-0 flex-1">
              <strong>{{ uiText('更新订阅来源', 'Update subscriptions') }}</strong>
              <small>{{ uiText('查看各来源最近刷新结果，按需拉取。', 'Review each source’s last refresh before fetching.') }}</small>
            </span>
            <ArrowRightIcon class="w-4 h-4 shrink-0 text-base-content/50" />
          </button>
          <button
            type="button"
            data-testid="overview-publications"
            class="csp-action-row w-full text-left"
            @click="navigateTo('publications')"
          >
            <span class="min-w-0 flex-1">
              <strong>{{ uiText('预览并导出', 'Preview and export') }}</strong>
              <small>{{ uiText('选择客户端，检查结果，再下载或发布。', 'Choose a client and review before downloading or publishing.') }}</small>
            </span>
            <ArrowRightIcon class="w-4 h-4 shrink-0 text-base-content/50" />
          </button>
        </div>
      </section>

      <aside class="min-w-0 space-y-2">
        <h2 class="text-[11px] font-medium uppercase tracking-[0.06em] text-base-content/55">
          {{ t('dashboard.healthTitle') }}
        </h2>
        <div
          class="csp-section space-y-2.5 text-xs"
          data-testid="health-telemetry-card"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="flex items-center gap-2 font-medium text-base-content">
              <span
                class="w-2 h-2 rounded-full shrink-0"
                data-testid="health-status-indicator"
                :class="healthStatus === 'healthy' ? 'bg-success' : healthStatus === 'unhealthy' ? 'bg-error' : 'bg-warning'"
              />
              <span data-testid="health-status-desc" aria-live="polite">
                {{ healthStatus === 'healthy' ? uiText('服务在线', 'Service online') : healthStatus === 'unhealthy' ? uiText('连接失败，请重试', 'Connection failed. Retry.') : uiText('正在连接…', 'Connecting…') }}
              </span>
            </span>
            <span
              v-if="healthStatus === 'healthy' && healthLatency !== null"
              data-testid="health-latency"
              class="font-mono text-[11px] px-1.5 py-0.5 rounded bg-[var(--csp-surface-muted)] border border-[var(--csp-border)] text-base-content/80"
            >
              {{ healthLatency }}ms
            </span>
          </div>
          <div class="flex items-center justify-between gap-2 pt-1 border-t border-[var(--csp-border)]">
            <span class="text-[11px] text-base-content/60">
              {{ uiText('仅代表控制台响应，不代表节点状态', 'Console response only, not node health') }}
            </span>
            <button
              type="button"
              class="btn btn-ghost btn-xs shrink-0"
              :disabled="refreshingHealth"
              data-testid="refresh-health-btn"
              @click="checkHealth"
            >
              {{ t('dashboard.refreshHealth') }}
            </button>
          </div>
        </div>
      </aside>
    </div>
  </section>
</template>
