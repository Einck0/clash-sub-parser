<script setup lang="ts">
import { uiText } from '../../locales/redesign'

export type SettingsCategory = 'connection' | 'probe' | 'filter' | 'security' | 'display'

export interface SettingsDomainCategory {
  id: SettingsCategory
  labelZh: string
  labelEn: string
  detailZh: string
  detailEn: string
}

defineProps<{
  categories: readonly SettingsDomainCategory[]
  active: SettingsCategory
  dirty: boolean
}>()

defineEmits<{ (event: 'select', id: SettingsCategory): void }>()
</script>

<template>
  <section class="csp-settings-section space-y-3" data-testid="settings-boundary-summary">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h2 class="csp-section-title">{{ uiText('设置工作区', 'Settings workspace') }}</h2>
        <p class="text-xs text-base-content/65 mt-1">{{ uiText('服务端配置保存到 CSP；主题和语言只保存在当前浏览器。每个分区独立读取和保存。', 'Server settings are saved to CSP; theme and language stay in this browser. Each section reads and saves independently.') }}</p>
      </div>
      <span class="badge badge-sm" :class="dirty ? 'badge-warning' : 'badge-ghost'" data-testid="settings-boundary-state">{{ dirty ? uiText('有未保存草稿', 'Unsaved drafts') : uiText('草稿已同步', 'Drafts synced') }}</span>
    </div>
    <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-5 gap-2" data-testid="settings-domain-cards">
      <button v-for="category in categories" :key="category.id" type="button" class="text-left rounded-lg border border-base-300 px-3 py-2 min-w-0 transition-colors" :class="active === category.id ? 'border-primary bg-base-200' : 'bg-base-100'" :aria-pressed="active === category.id" :data-testid="`settings-domain-${category.id}`" @click="$emit('select', category.id)">
        <span class="block text-sm font-medium break-words">{{ uiText(category.labelZh, category.labelEn) }}</span>
        <span class="block text-xs text-base-content/60 break-words mt-1">{{ uiText(category.detailZh, category.detailEn) }}</span>
      </button>
    </div>
  </section>
</template>
