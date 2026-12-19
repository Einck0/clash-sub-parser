<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  ArrowPathIcon,
  DocumentDuplicateIcon,
  EllipsisVerticalIcon,
  ListBulletIcon,
  StarIcon,
  TrashIcon,
  ExclamationCircleIcon,
  XMarkIcon,
} from '@heroicons/vue/24/outline'
import Popover from '../../ui/Popover.vue'
import Drawer from '../../ui/Drawer.vue'
import { t, currentLocale } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'
import {
  fetchRouteLabel,
  fetchFailureMessage,
  formatRefreshTime,
  formatFullDateTime,
  parseUserInfo,
  formatBytes,
  type SubscriptionRecord,
} from './useSubscriptions'

const props = defineProps<{
  subscription: SubscriptionRecord
  refreshing?: boolean
  toggling?: boolean
  settingPrimary?: boolean
  rowError?: string
  refreshResult?: { message: string; tone: 'success' | 'warning' | 'error'; readbackPending: boolean }
}>()

const emit = defineEmits<{
  (e: 'read-status'): void
  (e: 'refresh', sub: SubscriptionRecord): void
  (e: 'toggle', sub: SubscriptionRecord): void
  (e: 'set-primary', sub: SubscriptionRecord): void
  (e: 'open-entries', sub: SubscriptionRecord): void
  (e: 'edit', sub: SubscriptionRecord): void
  (e: 'confirm-remove', sub: SubscriptionRecord): void
  (e: 'copy', sub: SubscriptionRecord): void
  (e: 'clear-error', id: string): void
}>()

const parsedUserinfo = computed(() => parseUserInfo(props.subscription.userinfo))
const sourceName = computed(() => displayName(props.subscription.name, uiText('未命名订阅', 'Unnamed subscription'), props.subscription.id))
const sourceDetailsOpen = ref(false)
</script>

<template>
  <article
    data-testid="subscription-card"
    class="source-row csp-ledger-row min-w-0 w-full [overflow-wrap:anywhere]"
  >
    <div class="space-y-3 px-4 py-3 min-w-0 max-w-full">
      <div class="source-grid grid grid-cols-[minmax(0,1fr)_minmax(5rem,35%)] items-center gap-2 min-w-0" data-testid="subscription-card-header">
        <div class="min-w-0">
          <div class="flex items-center gap-1.5 min-w-0 flex-wrap">
            <h3 class="min-w-0 text-sm font-semibold [overflow-wrap:anywhere]"><button type="button" class="text-left hover:text-primary" @click="emit('edit', subscription)">{{ sourceName }}</button></h3>
            <span v-if="subscription.source_kind === 'manual'" class="badge badge-sm badge-outline">{{ uiText('手动 HTTP', 'Manual HTTP') }}</span>
            <span
              v-if="subscription.is_primary"
              class="badge badge-warning badge-sm font-medium shrink-0 gap-1 text-[11px]"
              data-testid="primary-sub-badge"
              :title="uiText('当前主力订阅，流量与过期时间将透传至客户端', 'Primary subscription: forwards traffic and expiry details to clients')"
            >
              <StarIcon class="h-3 w-3 fill-current" />
              {{ uiText('主订阅', 'Primary') }}
            </span>
          </div>
          <p v-if="subscription.prefix" class="mt-1 text-xs text-base-content/65 [overflow-wrap:anywhere]">{{ uiText('前缀', 'Prefix') }} · {{ subscription.prefix }}</p>
        </div>

        <button type="button" data-testid="subscription-toggle-btn" class="btn btn-ghost btn-sm justify-start gap-2 px-0 xl:px-1" :disabled="toggling" :aria-pressed="subscription.enabled" :title="subscription.enabled ? uiText('点击停用订阅源', 'Disable subscription') : uiText('点击启用订阅源', 'Enable subscription')" @click="emit('toggle', subscription)">
          <span aria-hidden="true" class="size-1.5 rounded-full shrink-0" :class="subscription.enabled ? 'bg-success' : 'bg-base-content/35'" />
          {{ subscription.enabled ? t('common.enabled') : t('common.disabled') }}
        </button>
        <div class="text-xs tabular-nums" data-testid="source-node-count">
          <span class="lg:sr-only text-[var(--csp-text-muted)]">{{ uiText('节点', 'Nodes') }} </span>
          <span class="font-mono font-semibold">{{ subscription.node_count ?? '—' }}</span>
        </div>
        <div class="min-w-0 text-xs space-y-1" data-testid="subscription-current-result">
          <p v-if="subscription.source_kind === 'manual'" class="text-xs text-base-content/70">{{ uiText('手动导入 · 无远程拉取', 'Manually imported · no remote fetch') }}</p>
          <p v-else-if="subscription.last_attempt" :class="subscription.last_attempt.outcome === 'failed' ? 'text-error' : subscription.last_attempt.outcome === 'partial' ? 'text-warning' : 'text-base-content/75'">{{ subscription.last_attempt.outcome === 'success' ? uiText('成功', 'Succeeded') : subscription.last_attempt.outcome === 'partial' ? uiText('部分采用', 'Partially applied') : subscription.last_attempt.outcome === 'failed' ? uiText('失败', 'Failed') : displayText(subscription.last_attempt.outcome) }} · {{ formatRefreshTime(subscription.last_attempt.finished_at || subscription.last_attempt.started_at, currentLocale) }}</p>
          <p v-else-if="subscription.last_refreshed_at" :class="{ 'text-error': subscription.last_refresh_outcome === 'failed', 'text-warning': subscription.last_refresh_outcome === 'partial' }">
            <template v-if="subscription.last_refresh_outcome === 'failed'">{{ t('subscriptions.outcomeFailed') }} · </template>
            <template v-else-if="subscription.last_refresh_outcome === 'partial'">{{ t('subscriptions.outcomePartial') }} · </template>
            {{ formatRefreshTime(subscription.last_refreshed_at, currentLocale) }}
          </p>
          <p v-else class="text-base-content/60">{{ t('subscriptions.neverRefreshed') }}</p>
          <p v-if="subscription.last_attempt?.outcome === 'failed' && !refreshResult && fetchFailureMessage(subscription.last_attempt)" class="text-error">{{ fetchFailureMessage(subscription.last_attempt) }}</p>
          <p v-if="subscription.last_attempt && subscription.applied_snapshot && subscription.last_attempt.fetch_id !== subscription.applied_snapshot.fetch_id" class="text-warning">{{ uiText('仍使用上次拉取的内容', 'Still using the previously fetched content') }}</p>
        </div>
        <div class="col-span-2 lg:col-span-1 flex flex-wrap lg:justify-end items-center gap-1 min-w-0 max-w-full">
          <!-- Refresh Button -->
          <button
            v-if="subscription.source_kind !== 'manual'"
            type="button"
            class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2 gap-1 touch-manipulation"
            data-testid="subscription-card-refresh-btn"
            :disabled="refreshing"
            :title="refreshing ? t('subscriptions.refreshing') : uiText('从订阅来源拉取新内容', 'Fetch new content from this source')"
            @click="emit('refresh', subscription)"
          >
            <ArrowPathIcon class="h-3.5 w-3.5" :class="{ 'animate-spin': refreshing }" />
            <span>{{ refreshing ? t('subscriptions.refreshing') : uiText('拉取来源', 'Fetch source') }}</span>
          </button>

          <!-- View Entries Button -->
          <button
            type="button"
            class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2 gap-1 touch-manipulation"
            data-testid="sub-view-entries"
            :title="t('subscriptions.viewEntries')"
            @click="emit('open-entries', subscription)"
          >
            <ListBulletIcon class="h-3.5 w-3.5" />
            <span>{{ t('subscriptions.viewEntries') }}</span>
          </button>

          <button type="button" class="btn btn-ghost btn-xs h-7 min-h-7 px-2" data-testid="subscription-edit-btn" @click="emit('edit', subscription)">{{ t('common.edit') }}</button>
          <button v-if="subscription.source_kind !== 'manual'" type="button" class="btn btn-ghost btn-xs h-7 min-h-7 px-2" data-testid="subscription-source-details"
            aria-haspopup="dialog" :aria-label="uiText(`用量与拉取记录：${sourceName}`, `Usage & fetch history: ${sourceName}`)"
            :title="uiText('用量与拉取记录', 'Usage & fetch history')" @click="sourceDetailsOpen = true">
            {{ uiText('详情', 'Details') }}
          </button>
          <!-- More Actions Popover -->
          <Popover placement="bottom-end" panel-class="w-44 max-w-[calc(100vw-2rem)]">
            <template #trigger="{ open, panelId }">
              <button
                type="button"
                data-testid="subscription-actions-trigger"
                class="csp-btn-subtle btn btn-xs h-7 min-h-7 w-7 btn-square touch-manipulation"
                :class="{ 'bg-[var(--csp-surface-active)]': open }"
                :aria-label="t('common.moreActions')"
                :title="t('common.moreActions')"
                aria-haspopup="menu"
                :aria-expanded="open"
                :aria-controls="panelId"
              >
                <EllipsisVerticalIcon class="h-4 w-4" />
              </button>
            </template>
            <template #default="{ close }">
              <ul role="none" class="menu menu-xs grid grid-cols-1 p-1 text-xs gap-0.5">
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-primary"
                    class="touch-manipulation py-1.5"
                    :disabled="subscription.is_primary || settingPrimary || subscription.source_kind === 'manual'"
                    @click="close(); emit('set-primary', subscription)"
                  >
                    <StarIcon class="h-3.5 w-3.5" :class="{ 'fill-current text-warning': subscription.is_primary }" />
                    <span>{{ subscription.is_primary ? uiText('当前主订阅', 'Current primary') : uiText('设为主订阅', 'Set as primary') }}</span>
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-copy"
                    class="touch-manipulation py-1.5"
                    @click="close(); emit('copy', subscription)"
                  >
                    <DocumentDuplicateIcon class="h-3.5 w-3.5" />
                    <span>{{ t('common.copy') }}</span>
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-delete"
                    class="text-error touch-manipulation py-1.5"
                    @click="close(); emit('confirm-remove', subscription)"
                  >
                    <TrashIcon class="h-3.5 w-3.5" />
                    <span>{{ t('common.delete') }}</span>
                  </button>
                </li>
              </ul>
            </template>
          </Popover>
        </div>
      </div>

      <!-- Refreshing feedback banner -->
      <div
        v-if="refreshing"
        data-testid="sub-refresh-loading"
        class="alert alert-info py-1.5 px-3 text-xs flex items-center gap-2 rounded-xl"
      >
        <span class="loading loading-spinner loading-xs shrink-0" />
        <span>{{ subscription.refresh_activity?.origin === 'scheduled' ? uiText('定时拉取正在进行', 'Scheduled fetch is running') : t('subscriptions.refreshing') }}</span>
      </div>

      <div v-if="refreshResult" role="status" class="space-y-2 text-sm break-words" :class="refreshResult.tone === 'success' ? 'text-success' : refreshResult.tone === 'error' ? 'text-error' : 'text-warning'" data-testid="subscription-fetch-receipt">
        <p>{{ refreshResult.message }}</p>
        <template v-if="refreshResult.readbackPending">
          <p>{{ uiText('列表尚未更新，请刷新列表确认结果。', 'The list has not been updated. Reload it to confirm the result.') }}</p>
          <button type="button" class="btn btn-sm btn-outline" @click="emit('read-status')">{{ uiText('刷新列表', 'Reload list') }}</button>
        </template>
      </div>

      <!-- Row-level Error message if present -->
      <div
        v-if="rowError"
        data-testid="sub-row-error"
        role="status"
        class="alert alert-error py-1.5 px-3 text-xs flex items-start justify-between gap-2 rounded-xl"
      >
        <div class="flex items-start gap-2 min-w-0 flex-1">
          <ExclamationCircleIcon class="h-4 w-4 shrink-0" />
          <span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(rowError) }}</span>
        </div>
        <button
          type="button"
          class="btn btn-ghost btn-xs btn-circle shrink-0"
          :aria-label="uiText('关闭错误提示', 'Dismiss error')"
          :title="uiText('关闭错误提示', 'Dismiss error')"
          @click="emit('clear-error', subscription.id)"
        >
          <XMarkIcon class="h-3.5 w-3.5" />
        </button>
      </div>

      <Drawer v-if="sourceDetailsOpen" v-model="sourceDetailsOpen" width-class="md:max-w-md"
        :title="sourceName" :description="uiText('用量与拉取记录', 'Usage & fetch history')">
        <div class="space-y-5 text-sm" data-testid="subscription-history">
      <!-- Userinfo Traffic stats if present -->
      <div
        v-if="subscription.userinfo && parsedUserinfo"
        data-testid="subscription-userinfo"
        class="space-y-3 min-w-0"
      >
        <div class="flex flex-wrap gap-2 items-center justify-between font-medium text-sm">
          <span>{{ uiText('流量与周期', 'Traffic and expiry') }}</span>
          <span v-if="parsedUserinfo.expireDate" class="font-mono">
            {{ uiText('到期', 'Expires') }}: {{ parsedUserinfo.expireDate }}
          </span>
          <span v-else class="opacity-50">{{ uiText('未提供到期时间', 'No expiry provided') }}</span>
        </div>
        <div v-if="parsedUserinfo.total > 0" class="space-y-1">
          <progress
            class="progress progress-primary w-full h-1.5"
            :aria-label="uiText('已用流量', 'Traffic used')" :value="parsedUserinfo.used"
            :max="parsedUserinfo.total"
          />
          <div class="flex flex-wrap gap-1 justify-between text-xs font-mono opacity-70">
            <span>{{ uiText('已用', 'Used') }}: {{ formatBytes(parsedUserinfo.used) }}</span>
            <span>{{ uiText('总计', 'Total') }}: {{ formatBytes(parsedUserinfo.total) }}</span>
            <span>{{ uiText('剩余', 'Remaining') }}: {{ formatBytes(parsedUserinfo.remaining) }}</span>
          </div>
        </div>
        <p v-else class="text-[var(--csp-text-muted)]">{{ uiText('来源未提供流量额度', 'No traffic quota reported') }}</p>
      </div>
      <p v-else class="text-[var(--csp-text-muted)]">{{ uiText('来源未提供用量和到期时间', 'Usage and expiry not reported') }}</p>

      <dl class="grid grid-cols-2 gap-4 text-sm">
        <div>
          <dt class="opacity-60">{{ t('subscriptions.interval') }}</dt>
          <dd class="font-mono mt-0.5">
            {{ Math.round(subscription.refresh_policy.interval_seconds / 60) }} {{ t('subscriptions.minutes') }}
          </dd>
        </div>
        <div>
          <dt class="opacity-60">{{ t('subscriptions.timeout') }}</dt>
          <dd class="font-mono mt-0.5">{{ subscription.refresh_policy.timeout_seconds }}s</dd>
        </div>
        <div>
          <dt class="opacity-60">{{ uiText('抓取路由设置', 'Fetch route setting') }}</dt>
          <dd class="mt-0.5" data-testid="subscription-fetch-route-value">{{ fetchRouteLabel(subscription.refresh_policy.fetch_route) }}</dd>
        </div>
        <div v-if="subscription.prefix">
          <dt class="opacity-60">{{ t('subscriptions.prefix') }}</dt>
          <dd class="font-mono mt-0.5">{{ subscription.prefix }}</dd>
        </div>
        <div class="min-w-0">
          <dt class="opacity-60">User-Agent</dt>
          <dd class="mt-0.5 break-all">{{ subscription.refresh_policy.user_agent_policy || uiText('跟随系统设置', 'Use system settings') }}</dd>
        </div>
        <div>
          <dt class="opacity-60">{{ t('subscriptions.nodeCount') }}</dt>
          <dd class="font-mono mt-0.5">{{ subscription.node_count ?? '-' }}</dd>
        </div>

        <div v-if="subscription.last_attempt || subscription.applied_snapshot" class="col-span-2 border-t border-base-300 pt-2 space-y-3" data-testid="subscription-snapshots">
          <div v-if="subscription.last_attempt">
            <dt class="text-base-content/70">{{ uiText('最近拉取尝试', 'Latest fetch attempt') }}</dt>
            <dd class="mt-1 space-y-1">
              <span class="badge badge-sm" :class="subscription.last_attempt.outcome === 'success' ? 'badge-success' : subscription.last_attempt.outcome === 'partial' ? 'badge-warning' : 'badge-error'">{{ subscription.last_attempt.outcome === 'success' ? uiText('成功', 'Succeeded') : subscription.last_attempt.outcome === 'partial' ? uiText('部分采用', 'Partially applied') : subscription.last_attempt.outcome === 'failed' ? uiText('失败', 'Failed') : subscription.last_attempt.outcome }}</span>
              <p v-if="subscription.last_attempt.outcome === 'failed' && fetchFailureMessage(subscription.last_attempt)" class="text-error">{{ fetchFailureMessage(subscription.last_attempt) }}</p>
              <dl class="grid grid-cols-2 sm:grid-cols-3 gap-x-3 gap-y-2 py-2 tabular-nums">
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('解析', 'Parsed') }}</dt><dd class="break-words">{{ subscription.last_attempt.parsed_count }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('有效', 'Valid') }}</dt><dd class="break-words">{{ subscription.last_attempt.valid_count }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('解析拒绝', 'Parser-rejected') }}</dt><dd class="break-words">{{ subscription.last_attempt.error_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('配置过滤', 'Filtered') }}</dt><dd class="break-words">{{ subscription.last_attempt.filtered_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0" data-testid="subscription-last-attempt-notices"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('公告', 'Notices') }}</dt><dd class="break-words">{{ subscription.last_attempt.notices_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0" data-testid="subscription-last-attempt-conflicts"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('冲突', 'Conflicts') }}</dt><dd class="break-words">{{ subscription.last_attempt.conflicts_count ?? uiText('未知', 'Unknown') }}</dd></div>
              </dl>
              <time :datetime="subscription.last_attempt.finished_at || subscription.last_attempt.started_at">{{ formatFullDateTime(subscription.last_attempt.finished_at || subscription.last_attempt.started_at, currentLocale) }}</time>
            </dd>
          </div>
          <div>
            <dt class="text-base-content/70">{{ uiText('当前使用的内容', 'Content in use') }}</dt>
            <dd v-if="subscription.applied_snapshot" class="mt-1 space-y-1">
              <p>{{ uiText('来源有效条目（非去重节点）', 'Valid source entries (before node deduplication)') }}: {{ subscription.applied_snapshot.valid_count }}</p>
              <dl class="grid grid-cols-2 sm:grid-cols-3 gap-x-3 gap-y-2 py-1 tabular-nums" data-testid="subscription-applied-counts">
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('解析', 'Parsed') }}</dt><dd class="break-words">{{ subscription.applied_snapshot.parsed_count }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('解析拒绝', 'Parser-rejected') }}</dt><dd class="break-words">{{ subscription.applied_snapshot.error_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('配置过滤', 'Filtered') }}</dt><dd class="break-words">{{ subscription.applied_snapshot.filtered_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('公告', 'Notices') }}</dt><dd class="break-words">{{ subscription.applied_snapshot.notices_count ?? uiText('未知', 'Unknown') }}</dd></div>
                <div class="min-w-0"><dt class="text-xs text-[var(--csp-text-muted)]">{{ uiText('冲突', 'Conflicts') }}</dt><dd class="break-words">{{ subscription.applied_snapshot.conflicts_count ?? uiText('未知', 'Unknown') }}</dd></div>
              </dl>
              <time :datetime="subscription.applied_snapshot.finished_at || subscription.applied_snapshot.started_at">{{ formatFullDateTime(subscription.applied_snapshot.finished_at || subscription.applied_snapshot.started_at, currentLocale) }}</time>
            </dd>
            <dd v-else>{{ uiText('尚未成功拉取内容', 'No content fetched successfully yet') }}</dd>
          </div>
        </div>
        <!-- Dedicated Last Refresh Row (col-span-2) -->
        <div v-if="!subscription.last_attempt && !subscription.applied_snapshot" class="col-span-2 pt-1 border-t border-base-300/50" data-testid="subscription-last-refresh">
          <dt class="opacity-60 text-[11px] mb-1">{{ t('subscriptions.lastRefreshed') }}</dt>
          <dd class="min-w-0">
            <div
              v-if="!subscription.last_refreshed_at"
              data-testid="sub-never-refreshed"
              class="text-xs opacity-50 italic"
            >
              {{ t('subscriptions.neverRefreshed') }}
            </div>
            <div
              v-else-if="subscription.last_refresh_outcome === 'success'"
              data-testid="sub-refresh-success"
              class="flex flex-wrap items-center gap-1.5 min-w-0"
            >
              <span class="badge badge-success badge-sm h-auto whitespace-nowrap text-success-content font-medium py-0.5">
                {{ t('subscriptions.outcomeSuccess') }}
              </span>
              <span
                data-testid="sub-refresh-time"
                class="truncate opacity-80"
                :title="formatFullDateTime(subscription.last_refreshed_at, currentLocale)"
              >
                {{ formatRefreshTime(subscription.last_refreshed_at, currentLocale) }}
              </span>
            </div>
            <div
              v-else-if="subscription.last_refresh_outcome === 'failed'"
              data-testid="sub-refresh-failed"
              class="flex flex-wrap items-center gap-1.5 min-w-0"
            >
              <span class="badge badge-error badge-sm h-auto whitespace-nowrap text-error-content font-medium py-0.5">
                {{ t('subscriptions.outcomeFailed') }}
              </span>
              <span
                data-testid="sub-refresh-time"
                class="truncate text-error font-medium"
                :title="formatFullDateTime(subscription.last_refreshed_at, currentLocale)"
              >
                {{ formatRefreshTime(subscription.last_refreshed_at, currentLocale) }}
              </span>
            </div>
            <div
              v-else-if="subscription.last_refresh_outcome === 'partial'"
              data-testid="sub-refresh-partial"
              class="flex flex-wrap items-center gap-1.5 min-w-0"
            >
              <span class="badge badge-warning badge-sm h-auto whitespace-nowrap text-warning-content font-medium py-0.5">
                {{ t('subscriptions.outcomePartial') }}
              </span>
              <span
                data-testid="sub-refresh-time"
                class="truncate opacity-80"
                :title="formatFullDateTime(subscription.last_refreshed_at, currentLocale)"
              >
                {{ formatRefreshTime(subscription.last_refreshed_at, currentLocale) }}
              </span>
            </div>
            <div
              v-else
              class="flex flex-wrap items-center gap-1.5 min-w-0"
            >
              <span class="badge badge-neutral badge-sm h-auto whitespace-nowrap font-medium py-0.5">
                {{ subscription.last_refresh_outcome || 'Unknown' }}
              </span>
              <span
                data-testid="sub-refresh-time"
                class="truncate opacity-80"
                :title="formatFullDateTime(subscription.last_refreshed_at, currentLocale)"
              >
                {{ formatRefreshTime(subscription.last_refreshed_at, currentLocale) }}
              </span>
            </div>
          </dd>
        </div>
      </dl>
        </div>
      </Drawer>
    </div>
  </article>
</template>

<style scoped>
.source-row { border-top: 1px solid var(--csp-border); }
.source-row:hover { background: var(--csp-row-hover); }
@media (max-width: 48rem), (pointer: coarse) {
  .source-grid .btn { min-height: 2.75rem; min-width: 2.75rem; height: auto; }
}
</style>
