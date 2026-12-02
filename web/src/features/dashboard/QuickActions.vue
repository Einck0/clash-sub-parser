<script setup lang="ts">
import { computed } from 'vue'
import {
  DocumentDuplicateIcon,
  ServerStackIcon,
  CpuChipIcon,
  ShieldCheckIcon,
  ArrowDownTrayIcon,
  Cog6ToothIcon,
  SparklesIcon,
} from '@heroicons/vue/24/outline'
import { uiText } from '../../locales'
import type { QuickActionItem } from './dashboardTypes'

const emit = defineEmits<{
  (e: 'navigate', routeName: string): void
}>()

const actions = computed<QuickActionItem[]>(() => [
  {
    id: 'subscriptions',
    title: uiText('订阅管理', 'Subscriptions'),
    description: uiText('管理上游订阅与节点拉取', 'Manage feeds & ingestion'),
    routeName: 'subscriptions',
    icon: DocumentDuplicateIcon,
  },
  {
    id: 'nodes',
    title: uiText('节点台账', 'Node Ledger'),
    description: uiText('查看可用节点与探针记录', 'Browse nodes & probe records'),
    routeName: 'nodes',
    icon: ServerStackIcon,
  },
  {
    id: 'policy',
    title: uiText('策略组编排', 'Policy Groups'),
    description: uiText('配置分流策略与故障转移', 'Configure policy trees & fallbacks'),
    routeName: 'policy',
    icon: CpuChipIcon,
  },
  {
    id: 'rules',
    title: uiText('分流规则库', 'Rule Desk'),
    description: uiText('分流分类、域名与IP规则', 'Manage routing rules & categories'),
    routeName: 'rules',
    icon: ShieldCheckIcon,
  },
  {
    id: 'publications',
    title: uiText('配置导出', 'Export Config'),
    description: uiText('生成Clash/Sing-box配置', 'Generate client subscription links'),
    routeName: 'publications',
    icon: ArrowDownTrayIcon,
  },
  {
    id: 'settings',
    title: uiText('系统设置', 'System Settings'),
    description: uiText('全局筛选、认证与偏好', 'Security, filters & preferences'),
    routeName: 'settings',
    icon: Cog6ToothIcon,
  },
])

function handleClick(routeName: string) {
  emit('navigate', routeName)
}
</script>

<template>
  <div class="csp-section" data-testid="quick-actions-card">
    <div class="space-y-3">
      <!-- Section Header -->
      <div class="flex items-center justify-between gap-2 min-w-0">
        <div class="flex items-center gap-2 min-w-0">
          <h3 class="text-sm sm:text-base font-bold text-base-content break-words">
            {{ uiText('快捷入口', 'Quick actions') }}
          </h3>
        </div>
      </div>

      <!-- Action Buttons Grid -->
      <div class="grid grid-cols-2 gap-2">
        <button
          v-for="action in actions"
          :key="action.id"
          type="button"
          :data-testid="`quick-action-${action.id}`"
          class="btn btn-ghost btn-sm h-auto py-2 px-1 flex flex-col items-start text-left gap-1 touch-manipulation"
          @click="handleClick(action.routeName)"
        >
          <div class="flex items-center gap-1.5 w-full">
            <component :is="action.icon" class="w-4 h-4 text-primary shrink-0" />
            <span class="font-semibold text-xs text-base-content break-words">{{ action.title }}</span>
          </div>
          <span class="text-[11px] text-base-content/60 font-normal whitespace-normal break-words w-full">
            {{ action.description }}
          </span>
        </button>
      </div>
    </div>
  </div>
</template>
