<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { RouterLink, useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import PageToolbar from '../../ui/PageToolbar.vue'
import { provideSettingsDrafts } from './useSettingsDraft'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import PublicBaseUrlSettings from './PublicBaseUrlSettings.vue'
import SubscriptionFetchSettings from './SubscriptionFetchSettings.vue'
import ProbeScheduleSettings from './ProbeScheduleSettings.vue'
import ProbeTimeoutSettings from './ProbeTimeoutSettings.vue'
import GlobalNodeFilterSettings from './GlobalNodeFilterSettings.vue'
import AuthSecuritySettings from './AuthSecuritySettings.vue'
import AppearanceSettings from './AppearanceSettings.vue'
import { useAuthSettings } from './useAuthSettings'
import SettingsBoundarySummary, { type SettingsDomainCategory } from './SettingsBoundarySummary.vue'

export type SettingsCategory = 'connection' | 'probe' | 'filter' | 'security' | 'display'
const categories: SettingsDomainCategory[] = [
  { id: 'connection', labelZh: '连接与订阅', labelEn: 'Connection & subscriptions', detailZh: '对外地址、来源拉取', detailEn: 'Public address, source fetching' },
  { id: 'probe', labelZh: '节点检测', labelEn: 'Node checks', detailZh: '自动巡检、检测超时', detailEn: 'Automatic checks, timeouts' },
  { id: 'filter', labelZh: '全局筛选', labelEn: 'Global filtering', detailZh: '候选节点、空组处理', detailEn: 'Candidate nodes, empty groups' },
  { id: 'security', labelZh: '访问安全', labelEn: 'Access & security', detailZh: '控制台与订阅认证', detailEn: 'Console and export authentication' },
  { id: 'display', labelZh: '外观与偏好', labelEn: 'Appearance & preferences', detailZh: '主题、语言、应用信息', detailEn: 'Theme, language, app information' },
]
const route = useRoute()
const router = useRouter()
const draftRegistry = provideSettingsDrafts()
const draftsDirty = draftRegistry.dirty
const activeCategory = computed<SettingsCategory>(() => {
  const section = route?.query.section
  return categories.some(category => category.id === section) ? section as SettingsCategory : 'connection'
})
function categoryLocation(section: SettingsCategory) {
  return { path: '/settings', query: { ...route?.query, section } as LocationQueryRaw }
}
function selectCategoryById(section: string) {
  if (categories.some(category => category.id === section)) void router.push(categoryLocation(section as SettingsCategory))
}
function selectCategory(event: Event) {
  const select = event.target as HTMLSelectElement
  const category = select.value as SettingsCategory
  select.value = activeCategory.value
  void router.push(categoryLocation(category))
}
const auth = useAuthSettings(dirty => !draftRegistry.hasOtherDrafts(dirty) || window.confirm(uiText(
  '认证设置保存成功后将重新连接控制台，其他分区的未保存草稿会丢失。确定继续吗？',
  'Saving authentication reconnects the console and discards unsaved drafts in other sections. Continue?'
)))
onMounted(() => { auth.syncStoredToken(); void auth.probeAuthMode() })
</script>

<template>
  <div class="csp-workspace space-y-4" data-testid="settings-view" :aria-busy="auth.isSavingSwitches.value || auth.isSavingToken.value || auth.isClearingToken.value">
    <PageToolbar :title="t('settings.title')">
      <template #actions><RouterLink :to="categoryLocation('security')" class="btn btn-ghost btn-sm" data-testid="auth-mode-badge" :aria-busy="auth.authMode.value === 'loading'" :class="{ 'text-warning': auth.authMode.value === 'open', 'text-error': auth.authMode.value === 'error' }">{{ auth.authMode.value === 'open' ? t('settings.authModeOpen') : auth.authMode.value === 'token' ? t('settings.authModeProtected') : auth.authMode.value === 'loading' ? t('settings.authModeProbing') : t('settings.authModeError') }}</RouterLink></template>
    </PageToolbar>
    <p v-if="draftsDirty" class="text-sm text-warning border-l-2 border-warning pl-3" role="status" data-testid="settings-unsaved-summary">{{ uiText('有未保存的修改。离开设置或刷新前，请在对应分区保存。', 'Some changes are unsaved. Save them in their sections before leaving Settings or refreshing.') }}</p>
    <SettingsBoundarySummary :categories="categories" :active="activeCategory" :dirty="draftsDirty" @select="selectCategoryById" />
    <div class="grid grid-cols-1 md:grid-cols-[13rem_minmax(0,1fr)] gap-6 items-start">
      <aside class="md:sticky md:top-20">
        <div class="md:hidden"><label for="settings-category-select" class="sr-only">{{ uiText('设置分类', 'Settings category') }}</label><select id="settings-category-select" :value="activeCategory" class="select select-sm w-full" data-testid="settings-category-select" @change="selectCategory"><option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ uiText(cat.labelZh, cat.labelEn) }}</option></select></div>
        <nav class="hidden md:flex flex-col gap-1" :aria-label="uiText('设置分类', 'Settings categories')"><RouterLink v-for="cat in categories" :key="cat.id" :to="categoryLocation(cat.id)" :aria-current="activeCategory === cat.id ? 'page' : undefined" class="csp-settings-link" :class="{ 'bg-base-200 text-base-content': activeCategory === cat.id }" :data-testid="`settings-tab-${cat.id}`"><span class="font-medium text-sm">{{ uiText(cat.labelZh, cat.labelEn) }}</span><span class="text-xs text-base-content/60">{{ uiText(cat.detailZh, cat.detailEn) }}</span></RouterLink></nav>
      </aside>
      <fieldset :disabled="auth.isSavingSwitches.value || auth.isSavingToken.value || auth.isClearingToken.value" class="csp-settings-content min-w-0">
        <!-- Mounted panels preserve drafts through query/back navigation. Each keeps its own save/read state. -->
        <div v-show="activeCategory === 'connection'" class="space-y-7" data-testid="settings-panel-connection"><PublicBaseUrlSettings /><SubscriptionFetchSettings /></div>
        <div v-show="activeCategory === 'probe'" class="space-y-7" data-testid="settings-panel-probe"><section class="csp-settings-section" data-testid="probe-schedule-card"><header class="space-y-1 mb-4"><h2 class="csp-section-title">{{ t('settings.probeScheduleTitle') }}</h2><p class="text-xs text-base-content/65">{{ t('settings.probeScheduleSubtitle') }}</p></header><ProbeScheduleSettings /></section><ProbeTimeoutSettings /></div>
        <div v-show="activeCategory === 'filter'" data-testid="settings-panel-filter"><GlobalNodeFilterSettings /></div>
        <div v-show="activeCategory === 'security'" data-testid="settings-panel-security"><AuthSecuritySettings :auth="auth" /></div>
        <div v-show="activeCategory === 'display'" data-testid="settings-panel-display"><AppearanceSettings /></div>
      </fieldset>
    </div>
  </div>
</template>
