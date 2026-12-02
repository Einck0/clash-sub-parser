<script setup lang="ts">
import { computed } from 'vue'
import {
  ArrowPathIcon,
  DocumentDuplicateIcon,
  EllipsisVerticalIcon,
  ListBulletIcon,
  PencilSquareIcon,
  StarIcon,
  TrashIcon,
  ExclamationCircleIcon,
  XMarkIcon,
} from '@heroicons/vue/24/outline'
import Popover from '../../ui/Popover.vue'
import { t, currentLocale } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'
import {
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
</script>

<template>
  <article
    data-testid="subscription-card"
    class="csp-ledger-row min-w-0 w-full bg-base-100"
  >
    <div class="space-y-3 p-3 sm:p-4 min-w-0 max-w-full">
      <!-- Card Header -->
      <div class="flex flex-wrap items-start justify-between gap-2 min-w-0" data-testid="subscription-card-header">
        <div class="min-w-0 flex-1 basis-48">
          <div class="flex items-center gap-1.5 min-w-0 flex-wrap">
            <h3 class="break-words font-semibold text-sm text-base-content">{{ displayName(subscription.name, uiText('未命名订阅', 'Unnamed subscription'), subscription.id) }}</h3>
            <span
              v-if="subscription.is_primary"
              class="badge badge-warning badge-sm font-semibold shrink-0 gap-1 text-[11px]"
              data-testid="primary-sub-badge"
              :title="uiText('当前主力订阅，流量与过期时间将透传至客户端', 'Primary subscription: forwards traffic and expiry details to clients')"
            >
              <StarIcon class="h-3 w-3 fill-current" />
              {{ uiText('主订阅', 'Primary') }}
            </span>
          </div>
          <p class="mt-1 text-xs text-base-content/65">{{ uiText('当前节点', 'Current nodes') }} {{ subscription.node_count ?? '—' }}<span v-if="subscription.prefix"> · {{ uiText('前缀', 'Prefix') }} {{ subscription.prefix }}</span></p>
        </div>

        <div class="flex flex-wrap items-center gap-1.5 min-w-0 max-w-full">
          <!-- Refresh Button -->
          <button
            type="button"
            class="btn btn-ghost btn-xs border border-base-300/80 px-2 gap-1 touch-manipulation hover:bg-base-300 rounded-lg"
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
            class="btn btn-ghost btn-xs border border-base-300/80 px-2 gap-1 touch-manipulation hover:bg-base-300 rounded-lg"
            data-testid="sub-view-entries"
            :title="t('subscriptions.viewEntries')"
            @click="emit('open-entries', subscription)"
          >
            <ListBulletIcon class="h-3.5 w-3.5" />
            <span>{{ t('subscriptions.viewEntries') }}</span>
          </button>

          <!-- Toggle Button -->
          <button
            type="button"
            data-testid="subscription-toggle-btn"
            class="btn btn-xs gap-1 touch-manipulation transition-all rounded-lg"
            :class="subscription.enabled ? 'btn-success btn-outline' : 'btn-ghost text-base-content/60 border border-base-300'"
            :disabled="toggling"
            :title="subscription.enabled ? uiText('点击停用订阅源', 'Disable subscription') : uiText('点击启用订阅源', 'Enable subscription')"
            @click="emit('toggle', subscription)"
          >
            <span
              class="w-2 h-2 rounded-full"
              :class="subscription.enabled ? 'bg-success animate-pulse' : 'bg-base-content/40'"
            />
            <span>{{ subscription.enabled ? t('common.enabled') : t('common.disabled') }}</span>
          </button>

          <button type="button" class="btn btn-ghost btn-xs" data-testid="subscription-edit-btn" @click="emit('edit', subscription)">{{ t('common.edit') }}</button>
          <!-- More Actions Popover -->
          <Popover placement="bottom-end" panel-class="w-44 max-w-[calc(100vw-2rem)]">
            <template #trigger="{ open, panelId }">
              <button
                type="button"
                data-testid="subscription-actions-trigger"
                class="btn btn-ghost btn-xs btn-square border border-base-300/80 touch-manipulation rounded-lg"
                :class="{ 'bg-base-300': open }"
                :aria-label="t('common.moreActions')"
                aria-haspopup="menu"
                :aria-expanded="open"
                :aria-controls="panelId"
              >
                <EllipsisVerticalIcon class="h-4 w-4" />
              </button>
            </template>
            <template #default="{ close }">
              <ul role="none" class="menu menu-xs p-1 text-xs gap-0.5">
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-refresh"
                    class="touch-manipulation py-1.5"
                    :disabled="refreshing"
                    @click="close(); emit('refresh', subscription)"
                  >
                    <ArrowPathIcon class="h-3.5 w-3.5" :class="{ 'animate-spin': refreshing }" />
                    <span>{{ refreshing ? t('subscriptions.refreshing') : uiText('拉取来源', 'Fetch source') }}</span>
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-edit"
                    class="touch-manipulation py-1.5"
                    @click="close(); emit('edit', subscription)"
                  >
                    <PencilSquareIcon class="h-3.5 w-3.5" />
                    <span>{{ t('common.edit') }}</span>
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    role="menuitem"
                    tabindex="-1"
                    data-testid="sub-action-primary"
                    class="touch-manipulation py-1.5"
                    :disabled="subscription.is_primary || settingPrimary"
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

      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs" data-testid="subscription-current-result">
        <span v-if="subscription.last_attempt" :class="subscription.last_attempt.outcome === 'failed' ? 'text-error' : subscription.last_attempt.outcome === 'partial' ? 'text-warning' : 'text-base-content/70'">{{ uiText('最近刷新', 'Last fetch') }} · {{ subscription.last_attempt.outcome === 'success' ? uiText('成功', 'Succeeded') : subscription.last_attempt.outcome === 'partial' ? uiText('部分采用', 'Partially applied') : uiText('失败', 'Failed') }} · {{ formatRefreshTime(subscription.last_attempt.finished_at || subscription.last_attempt.started_at, currentLocale) }}</span>
        <span v-if="subscription.last_attempt && subscription.applied_snapshot && subscription.last_attempt.fetch_id !== subscription.applied_snapshot.fetch_id" class="text-warning">{{ uiText('保留上次可用数据', 'Previous usable data retained') }}</span>
        <span v-if="!subscription.last_refreshed_at && !subscription.last_attempt" class="text-base-content/65">{{ t('subscriptions.neverRefreshed') }}</span>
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
        <p v-if="refreshResult.readbackPending">{{ uiText('列表状态尚未读回确认。', 'List state has not yet been read back.') }}</p>
        <button type="button" class="btn btn-sm btn-outline" @click="emit('read-status')">{{ uiText('读取最新状态', 'Read latest status') }}</button>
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
          aria-label="Dismiss error"
          @click="emit('clear-error', subscription.id)"
        >
          <XMarkIcon class="h-3.5 w-3.5" />
        </button>
      </div>

      <details class="text-xs">
        <summary class="cursor-pointer text-base-content/65 py-1">{{ uiText('流量、刷新策略与来源详情', 'Usage, refresh policy & source details') }}</summary>
      <!-- Userinfo Traffic stats if present -->
      <div
        v-if="subscription.userinfo && parsedUserinfo"
        data-testid="subscription-userinfo"
        class="rounded-xl border border-base-300/80 bg-base-100/70 p-2.5 text-xs space-y-1.5"
      >
        <div class="flex items-center justify-between font-medium text-[11px] opacity-75">
          <span>{{ uiText('流量与周期', 'Traffic and expiry') }}</span>
          <span v-if="parsedUserinfo.expireDate" class="font-mono">
            {{ uiText('到期', 'Expires') }}: {{ parsedUserinfo.expireDate }}
          </span>
          <span v-else class="opacity-50">{{ uiText('未提供到期时间', 'No expiry provided') }}</span>
        </div>
        <div v-if="parsedUserinfo.total > 0" class="space-y-1">
          <progress
            class="progress progress-primary w-full h-1.5"
            :value="parsedUserinfo.used"
            :max="parsedUserinfo.total"
          />
          <div class="flex justify-between text-[11px] font-mono opacity-70">
            <span>{{ uiText('已用', 'Used') }}: {{ formatBytes(parsedUserinfo.used) }}</span>
            <span>{{ uiText('总计', 'Total') }}: {{ formatBytes(parsedUserinfo.total) }}</span>
            <span>{{ uiText('剩余', 'Remaining') }}: {{ formatBytes(parsedUserinfo.remaining) }}</span>
          </div>
        </div>
      </div>

      <!-- Metadata definition list -->
      <dl class="grid grid-cols-2 gap-2 text-xs">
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
        <div v-if="subscription.prefix">
          <dt class="opacity-60">{{ t('subscriptions.prefix') }}</dt>
          <dd class="font-mono mt-0.5 truncate">{{ subscription.prefix }}</dd>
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
              <p class="tabular-nums">{{ uiText('解析 / 有效 / 解析拒绝 / 配置过滤', 'Parsed / valid / parser-rejected / filtered') }}: {{ subscription.last_attempt.parsed_count }} / {{ subscription.last_attempt.valid_count }} / {{ subscription.last_attempt.error_count ?? uiText('未知', 'unknown') }} / {{ subscription.last_attempt.filtered_count ?? uiText('未知', 'unknown') }}</p>
              <p v-if="subscription.last_attempt.error_count == null || subscription.last_attempt.filtered_count == null" class="text-base-content/70">{{ uiText('历史未记录的计数显示未知，不把配置过滤当作解析错误。', 'Unrecorded historical counts are unknown; configured filtering is not a parse error.') }}</p>
              <time :datetime="subscription.last_attempt.finished_at || subscription.last_attempt.started_at">{{ formatFullDateTime(subscription.last_attempt.finished_at || subscription.last_attempt.started_at, currentLocale) }}</time>
            </dd>
          </div>
          <div>
            <dt class="text-base-content/70">{{ uiText('当前采用的来源快照', 'Currently applied source snapshot') }}</dt>
            <dd v-if="subscription.applied_snapshot" class="mt-1 space-y-1">
              <p>{{ uiText('来源有效条目（非去重节点）', 'Valid source entries (before node deduplication)') }}: {{ subscription.applied_snapshot.valid_count }}</p>
              <time :datetime="subscription.applied_snapshot.finished_at || subscription.applied_snapshot.started_at">{{ formatFullDateTime(subscription.applied_snapshot.finished_at || subscription.applied_snapshot.started_at, currentLocale) }}</time>
              <p v-if="subscription.last_attempt?.fetch_id !== subscription.applied_snapshot.fetch_id" class="text-warning">{{ uiText('最近尝试未替换此快照，正在保留原数据。', 'The latest attempt did not replace this snapshot; prior data is retained.') }}</p>
            </dd>
            <dd v-else>{{ uiText('尚无已采用快照', 'No applied snapshot yet') }}</dd>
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
      </details>
    </div>
  </article>
</template>
