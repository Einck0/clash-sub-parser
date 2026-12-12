<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { RouterLink, useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import PageToolbar from '../../ui/PageToolbar.vue'
import SettingsPanel from './SettingsPanel.vue'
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

export type SettingsCategory = 'connection' | 'probe' | 'filter' | 'security' | 'display'
const categories: { id: SettingsCategory; labelZh: string; labelEn: string; detailZh: string; detailEn: string }[] = [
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
const dirtySections = draftRegistry.dirtySections
const activeCategory = computed<SettingsCategory>(() => {
  const section = route?.query.section
  return categories.some(category => category.id === section) ? section as SettingsCategory : 'connection'
})
function categoryLocation(section: SettingsCategory) {
  return { path: '/settings', query: { ...route?.query, section } as LocationQueryRaw }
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
  <div class="csp-workspace space-y-5" data-testid="settings-view" :aria-busy="auth.isSavingSwitches.value || auth.isSavingToken.value || auth.isClearingToken.value">
    <PageToolbar :title="t('settings.title')" :description="uiText('按领域管理连接、巡检、筛选和访问边界。每个分区独立读取与保存。', 'Manage connection, checks, filtering, and access boundaries by domain. Each section reads and saves independently.')">
      <template #actions><RouterLink :to="categoryLocation('security')" class="csp-btn-subtle btn btn-sm h-9 min-h-9" data-testid="auth-mode-badge" :aria-busy="auth.authMode.value === 'loading'" :class="{ 'text-warning': auth.authMode.value === 'open', 'text-error': auth.authMode.value === 'error' }">{{ auth.authMode.value === 'open' ? t('settings.authModeOpen') : auth.authMode.value === 'token' ? t('settings.authModeProtected') : auth.authMode.value === 'loading' ? t('settings.authModeProbing') : t('settings.authModeError') }}</RouterLink></template>
      <template #default>
        <div class="w-full space-y-2" data-testid="settings-navigation">
          <div class="md:hidden"><label for="settings-category-select" class="sr-only">{{ uiText('设置分类', 'Settings category') }}</label><select id="settings-category-select" :value="activeCategory" class="select select-sm w-full" data-testid="settings-category-select" @change="selectCategory"><option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ uiText(cat.labelZh, cat.labelEn) }}{{ dirtySections.has(cat.id) ? uiText(' · 未保存', ' · Unsaved') : '' }}</option></select></div>
          <nav class="csp-tabs hidden md:flex w-full overflow-x-auto" :aria-label="uiText('设置分类', 'Settings categories')"><RouterLink v-for="cat in categories" :key="cat.id" :to="categoryLocation(cat.id)" :aria-current="activeCategory === cat.id ? 'page' : undefined" class="csp-tab shrink-0" :class="{ 'csp-tab-active': activeCategory === cat.id }" :data-testid="`settings-tab-${cat.id}`"><span>{{ uiText(cat.labelZh, cat.labelEn) }}</span><span class="sr-only">{{ uiText(cat.detailZh, cat.detailEn) }}</span><span v-if="dirtySections.has(cat.id)" class="text-warning text-xs" :data-testid="`settings-dirty-${cat.id}`">{{ uiText('未保存', 'Unsaved') }}</span></RouterLink></nav>
        </div>
      </template>
    </PageToolbar>
    <div v-if="draftsDirty" class="csp-control-surface space-y-2 text-xs sm:text-sm" role="status" data-testid="settings-unsaved-summary">
      <p class="text-warning">{{ uiText('有未保存的修改。离开设置或刷新前，请在对应分区保存。', 'Some changes are unsaved. Save them in their sections before leaving Settings or refreshing.') }}</p>
      <div class="flex flex-wrap gap-2"><template v-for="cat in categories" :key="cat.id"><RouterLink v-if="dirtySections.has(cat.id)" :to="categoryLocation(cat.id)" class="link link-hover font-medium" :data-testid="`settings-draft-link-${cat.id}`">{{ uiText(cat.labelZh, cat.labelEn) }}</RouterLink></template></div>
    </div>
    <fieldset :disabled="auth.isSavingSwitches.value || auth.isSavingToken.value || auth.isClearingToken.value" class="csp-settings-content min-w-0">
        <!-- Mounted panels preserve drafts through query/back navigation. Each keeps its own save/read state. -->
        <div v-show="activeCategory === 'connection'" class="space-y-7" data-testid="settings-panel-connection"><PublicBaseUrlSettings /><SubscriptionFetchSettings /></div>
        <div v-show="activeCategory === 'probe'" class="space-y-7" data-testid="settings-panel-probe"><SettingsPanel data-testid="probe-schedule-card" :title="t('settings.probeScheduleTitle')" :description="t('settings.probeScheduleSubtitle')"><ProbeScheduleSettings /></SettingsPanel><ProbeTimeoutSettings /></div>
        <div v-show="activeCategory === 'filter'" data-testid="settings-panel-filter"><GlobalNodeFilterSettings /></div>
        <div v-show="activeCategory === 'security'" data-testid="settings-panel-security"><AuthSecuritySettings :auth="auth" /></div>
        <div v-show="activeCategory === 'display'" data-testid="settings-panel-display"><AppearanceSettings /></div>
    </fieldset>
  </div>
</template>

<style scoped>
.csp-settings-content { width: 100%; }
.csp-settings-content :deep(.csp-settings-section) {
  border: 0;
  border-radius: 0;
  background: transparent;
  box-shadow: none;
}
.csp-settings-content :deep([data-testid="settings-panel-connection"] > section + section),
.csp-settings-content :deep([data-testid="settings-panel-probe"] > section + section),
.csp-settings-content :deep([data-testid="auth-security-settings"] > section + section),
.csp-settings-content :deep([data-testid="appearance-settings"] > section + section) {
  border-top: 1px solid var(--csp-border);
}
.csp-settings-content :deep(fieldset) { min-width: 0; }
.csp-settings-content :deep(p), .csp-settings-content :deep(dd) { overflow-wrap: anywhere; }
</style>
