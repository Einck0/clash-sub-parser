<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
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
  { id: 'display', labelZh: '外观与偏好', labelEn: 'Appearance', detailZh: '主题、语言', detailEn: 'Theme, language' },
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
const reconnecting = computed(() => auth.isSavingSwitches.value || auth.isSavingToken.value || auth.isClearingToken.value)
const modeLabel = computed(() => t({
  open: 'settings.authModeOpen', token: 'settings.authModeProtected',
  loading: 'settings.authModeProbing', error: 'settings.authModeError',
}[auth.authMode.value]))
watch(activeCategory, () => { auth.showStoredToken.value = false })
onMounted(() => { auth.syncStoredToken(); void auth.probeAuthMode() })
</script>

<template>
  <div class="csp-workspace space-y-4" data-testid="settings-view" :aria-busy="reconnecting">
    <PageToolbar :title="t('settings.title')">
      <template #actions>
        <RouterLink :to="categoryLocation('security')" class="btn btn-sm csp-btn-subtle min-h-11" data-testid="auth-mode-badge"
          :aria-busy="auth.authMode.value === 'loading'" :aria-current="activeCategory === 'security' ? 'location' : undefined"
          :aria-label="`${uiText('访问安全', 'Access & security')}: ${modeLabel}`">
          <span :class="{ 'text-warning': auth.authMode.value === 'open', 'text-error': auth.authMode.value === 'error', 'text-success': auth.authMode.value === 'token' }">{{ modeLabel }}</span>
        </RouterLink>
      </template>
      <template #default>
        <div class="w-full min-w-0" data-testid="settings-navigation">
          <label class="block md:hidden">
            <span class="sr-only">{{ uiText('设置分类', 'Settings category') }}</span>
            <select id="settings-category-select" :value="activeCategory" class="select min-h-11 w-full" data-testid="settings-category-select" @change="selectCategory">
              <option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ uiText(cat.labelZh, cat.labelEn) }}{{ dirtySections.has(cat.id) ? uiText(' · 未保存', ' · Unsaved') : '' }}</option>
            </select>
          </label>
          <nav class="hidden md:grid grid-cols-5 gap-1 rounded-lg p-1 bg-base-content/5" :aria-label="uiText('设置分类', 'Settings categories')">
            <RouterLink v-for="cat in categories" :key="cat.id" :to="categoryLocation(cat.id)" custom v-slot="{ href, navigate }">
              <a :href="href" @click="navigate" :aria-current="activeCategory === cat.id ? 'page' : undefined"
                class="csp-tab flex flex-col justify-center min-h-11 min-w-0" :class="{ 'csp-tab-active': activeCategory === cat.id }" :data-testid="`settings-tab-${cat.id}`">
                <span>{{ uiText(cat.labelZh, cat.labelEn) }}</span>
                <span v-if="dirtySections.has(cat.id)" class="text-warning text-xs" :data-testid="`settings-dirty-${cat.id}`">{{ uiText('未保存', 'Unsaved') }}</span>
                <span v-else class="text-xs font-normal text-[var(--csp-text-muted)]">{{ uiText(cat.detailZh, cat.detailEn) }}</span>
              </a>
            </RouterLink>
          </nav>
        </div>
      </template>
    </PageToolbar>
    <div v-if="draftsDirty" class="flex flex-wrap items-center gap-x-4 text-[13px]" role="status" data-testid="settings-unsaved-summary">
      <span class="text-warning">{{ uiText('未保存', 'Unsaved') }}</span>
      <template v-for="cat in categories" :key="cat.id">
        <RouterLink v-if="dirtySections.has(cat.id)" :to="categoryLocation(cat.id)" class="link link-hover text-primary font-medium py-3" :aria-current="cat.id === activeCategory ? 'location' : undefined" :data-testid="`settings-draft-link-${cat.id}`">{{ uiText(cat.labelZh, cat.labelEn) }}</RouterLink>
      </template>
    </div>
    <fieldset :disabled="reconnecting" class="csp-settings-content min-w-0">
      <!-- Mounted panels preserve drafts through query/back navigation. Each keeps its own save/read state. -->
      <div v-show="activeCategory === 'connection'" data-testid="settings-panel-connection">
        <PublicBaseUrlSettings />
        <SubscriptionFetchSettings />
      </div>
      <div v-show="activeCategory === 'probe'" data-testid="settings-panel-probe">
        <SettingsPanel data-testid="probe-schedule-card" :title="t('settings.probeScheduleTitle')" :description="t('settings.probeScheduleSubtitle')">
          <ProbeScheduleSettings />
        </SettingsPanel>
        <ProbeTimeoutSettings />
      </div>
      <div v-show="activeCategory === 'filter'" data-testid="settings-panel-filter"><GlobalNodeFilterSettings /></div>
      <div v-show="activeCategory === 'security'" data-testid="settings-panel-security"><AuthSecuritySettings :auth="auth" /></div>
      <div v-show="activeCategory === 'display'" data-testid="settings-panel-display"><AppearanceSettings /></div>
    </fieldset>
  </div>
</template>

<style scoped>
.csp-settings-content { width: 100%; }
.csp-settings-content :deep(.settings-panel + .settings-panel) {
  border-top: 1px solid var(--csp-border);
}
.csp-settings-content :deep(fieldset) { min-width: 0; }
.csp-settings-content :deep(p), .csp-settings-content :deep(dd) { overflow-wrap: anywhere; }
@media (pointer: coarse), (max-width: 767px) {
  .csp-settings-content :deep(:is(.btn, .select, .input, .csp-tab)) { min-height: 2.75rem; }
  .csp-settings-content :deep(:is(.input, .select, .textarea)) { font-size: 1rem; }
}
</style>
