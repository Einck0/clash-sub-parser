<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PreferenceControls from '../../shared/ui/PreferenceControls.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiConfirm from '../../shared/ui/UiConfirm.vue'
import { useServices } from '../../shared/services'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import FilterEditor from '../groups/FilterEditor.vue'
import { validateFilter } from '../groups/filterModel'
import { connectionSettings, probeSettings, filterSettings, KINDS, validSchedule, checkTimeout, type Kind } from './models'
import { createSecurityDesk } from './security'
import { settingsSections } from './sections'
import EndpointStatus from './EndpointStatus.vue'
const { t } = useI18n(), { api, session, queryClient } = useServices(), route = useRoute()
const connectionModels = connectionSettings(api), probeModels = probeSettings(api), filterModel = filterSettings(api), securityModel = createSecurityDesk(api, session)
const publicURL = reactive(connectionModels.publicURL), fetchSettings = reactive(connectionModels.fetch), schedule = reactive(probeModels.schedule), timeout = reactive(probeModels.timeout), filter = reactive(filterModel), security = reactive(securityModel)
const section = computed(() => String(route.params.section || 'connection'))
const filterInvalid = ref(false), securityAction = ref<'switches' | 'token' | 'clear'>('switches'), confirmSecurity = ref(false)
const models = [connectionModels.publicURL, connectionModels.fetch, probeModels.schedule, probeModels.timeout, filterModel]
const dirty = computed(() => models.some(m => m.dirty.value) || securityModel.dirty.value)
useLeaveGuard(dirty)
const nonSecurityDirty = computed(() => models.some(m => m.dirty.value))
function clear() { models.forEach(m => m.clear()); securityModel.clear(); filterInvalid.value = false; confirmSecurity.value = false }
const unregister = session.registerCleanup(clear)
onBeforeUnmount(() => { unregister(); clear() })
watch(() => session.canRead.value, readable => { if (readable) { models.forEach(m => { if (!m.saved.value && !m.busy.value) void m.load() }); if (!security.saved && !security.busy) void security.load() } }, { immediate: true })
function reload(model: { dirty: boolean; load: () => Promise<void> }) { if (!model.dirty || window.confirm(t('settingsDesk.discard'))) void model.load() }
watch(() => publicURL.saved?.public_base_url, value => { if (value !== undefined) void queryClient.invalidateQueries({ queryKey: ['exports', 'base'] }) })
async function savePublic() { await publicURL.save() }
function toggleKind(kind: Kind, event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  if (!checked && schedule.draft.kinds.length === 1) { (event.target as HTMLInputElement).checked = true; schedule.error = 'invalid'; return }
  schedule.draft.kinds = checked ? [...schedule.draft.kinds, kind] : schedule.draft.kinds.filter(k => k !== kind)
  schedule.error = ''
}
function saveSchedule() { if (!validSchedule(schedule.draft)) schedule.error = 'invalid'; else void schedule.save() }
function saveTimeout() { try { checkTimeout(timeout.draft); void timeout.save() } catch { timeout.error = 'invalid' } }
function saveFilter() { if (filterInvalid.value || !validateFilter(filter.draft.spec.conditions)) filter.error = 'invalid'; else void filter.save() }
function beginSecurity(action: 'switches' | 'token' | 'clear') { securityAction.value = action; confirmSecurity.value = true }
async function applySecurity() { confirmSecurity.value = false; await security.save(securityAction.value) }
const securityDescription = computed(() => [securityAction.value === 'clear' ? t('settingsDesk.clearTokenConfirm') : '', security.saved?.export_auth_enabled && !security.exports ? t('settingsDesk.publicWarning') : '', t('settingsDesk.authChangeHint')].filter(Boolean).join(' '))
</script>
<template>
  <WorkspacePage :description="t('settingsDesk.intro')">
    <nav class="section-nav" :aria-label="t('nav.settings')"><RouterLink v-for="item in settingsSections" :key="item" :to="`/settings/${item}`" :aria-current="section === item ? 'page' : undefined">{{ t(`settingsDesk.${item}`) }}</RouterLink></nav>
    <!-- Keep all editors mounted across section, locale and theme changes. -->
    <div v-show="section === 'connection'" class="settings-grid">
      <section class="setting-section"><h2>{{ t('settingsDesk.publicURL') }}</h2><p class="muted">{{ t('settingsDesk.publicHint') }}</p><fieldset v-if="publicURL.saved" :disabled="publicURL.busy || publicURL.accepted"><label>{{ t('settingsDesk.publicURL') }}<input v-model="publicURL.draft.public_base_url" type="url" placeholder="https://subscription.example" spellcheck="false"></label><p class="muted">{{ t('settingsDesk.saved') }}: {{ publicURL.saved.public_base_url || '—' }}</p></fieldset><EndpointStatus :loaded="!!publicURL.saved" :dirty="publicURL.dirty" :busy="publicURL.busy" :accepted="publicURL.accepted" :error="publicURL.error" :notice="publicURL.notice" :server-copy="publicURL.serverCopy" @save="savePublic" @reload="reload(publicURL)" @confirm="publicURL.confirmSave" @adopt="publicURL.adoptServer" /></section>
      <section class="setting-section"><h2>{{ t('settingsDesk.fetchTitle') }}</h2><p class="muted">{{ t('settingsDesk.fetchHint') }}</p>
        <dl v-if="fetchSettings.saved" class="settings-facts"><div><dt>{{ t('settingsDesk.configured') }}</dt><dd>{{ fetchSettings.saved.configured_proxy_endpoint || '—' }} · {{ t(fetchSettings.saved.credentials_present ? 'settingsDesk.credentials' : 'settingsDesk.noCredentials') }}</dd></div><div><dt>{{ t('settingsDesk.effective') }}</dt><dd>{{ fetchSettings.saved.effective_proxy_endpoint || t('settingsDesk.direct') }} · {{ t(fetchSettings.saved.effective_credentials_present ? 'settingsDesk.credentials' : 'settingsDesk.noCredentials') }}</dd></div><div><dt>{{ t('settingsDesk.source') }}</dt><dd>{{ ['environment', 'direct', 'settings'].includes(fetchSettings.saved.effective_source) ? t(`settingsDesk.${fetchSettings.saved.effective_source}`) : fetchSettings.saved.effective_source }}</dd></div></dl>
        <fieldset v-if="fetchSettings.saved" :disabled="fetchSettings.busy || fetchSettings.accepted"><label>{{ t('settingsDesk.mode') }}<select v-model="fetchSettings.draft.mode"><option v-for="mode in (['environment', 'direct', 'proxy'] as const)" :key="mode" :value="mode">{{ t(`settingsDesk.${mode}`) }}</option></select></label><label>{{ t('settingsDesk.replacement') }}<input v-model="fetchSettings.draft.replacement" type="password" autocomplete="new-password" spellcheck="false" :disabled="fetchSettings.draft.clear"></label><p class="muted">{{ t('settingsDesk.retain') }}</p><label class="settings-check"><input v-model="fetchSettings.draft.clear" type="checkbox">{{ t('settingsDesk.clearProxy') }}</label><UiButton @click="fetchSettings.draft = { mode: 'environment', replacement: '', clear: false }">{{ t('settingsDesk.defaults') }}</UiButton></fieldset>
        <EndpointStatus :loaded="!!fetchSettings.saved" :dirty="fetchSettings.dirty" :busy="fetchSettings.busy" :accepted="fetchSettings.accepted" :error="fetchSettings.error" :notice="fetchSettings.notice" :server-copy="fetchSettings.serverCopy" @save="fetchSettings.save" @reload="reload(fetchSettings)" @confirm="fetchSettings.confirmSave" @adopt="fetchSettings.adoptServer" />
      </section>
    </div>
    <div v-show="section === 'probes'" class="settings-grid">
      <section class="setting-section"><h2>{{ t('settingsDesk.schedule') }}</h2><p class="muted">{{ t('settingsDesk.scheduleHint') }}</p><p v-if="schedule.saved">{{ t('settingsDesk.nextDue') }}: {{ schedule.saved.next_due_at || t('settingsDesk.notScheduled') }}</p>
        <fieldset v-if="schedule.saved" :disabled="schedule.busy || schedule.accepted"><label class="settings-check"><input v-model="schedule.draft.enabled" type="checkbox">{{ t('settingsDesk.enabled') }}</label><div v-for="kind in KINDS" :key="kind" class="schedule-row"><label class="settings-check"><input type="checkbox" :checked="schedule.draft.kinds.includes(kind)" @change="toggleKind(kind, $event)">{{ t(`settingsDesk.kinds.${kind}`) }}</label><label>{{ t('settingsDesk.seconds') }}<input v-model.number="schedule.draft.kind_intervals_seconds[kind]" :aria-label="`${t(`settingsDesk.kinds.${kind}`)} ${t('settingsDesk.seconds')}`" type="number" min="60" max="604800" step="1"></label></div></fieldset>
        <details v-if="schedule.saved"><summary>{{ t('settingsDesk.saved') }}</summary><p>{{ schedule.saved.enabled ? t('settingsDesk.enabled') : t('settingsDesk.disabled') }}</p><ul><li v-for="kind in KINDS" :key="kind">{{ t(`settingsDesk.kinds.${kind}`) }} · {{ schedule.saved.kinds.includes(kind) ? '✓' : '—' }} · {{ schedule.saved.kind_intervals_seconds[kind] }} {{ t('settingsDesk.seconds') }}</li></ul></details>
        <EndpointStatus :loaded="!!schedule.saved" :dirty="schedule.dirty" :busy="schedule.busy" :accepted="schedule.accepted" :error="schedule.error" :notice="schedule.notice" :server-copy="schedule.serverCopy" @save="saveSchedule" @reload="reload(schedule)" @confirm="schedule.confirmSave" @adopt="schedule.adoptServer" />
      </section>
      <section class="setting-section"><h2>{{ t('settingsDesk.timeout') }}</h2><p class="muted">{{ t('settingsDesk.timeoutHint') }}</p><fieldset v-if="timeout.saved" :disabled="timeout.busy || timeout.accepted"><label>{{ t('settingsDesk.seconds') }}<input v-model.number="timeout.draft.probe_timeout_seconds" type="number" min="1" max="30" step="1"></label><p class="muted">{{ t('settingsDesk.saved') }}: {{ timeout.saved.probe_timeout_seconds }} {{ t('settingsDesk.seconds') }}</p></fieldset><EndpointStatus :loaded="!!timeout.saved" :dirty="timeout.dirty" :busy="timeout.busy" :accepted="timeout.accepted" :error="timeout.error" :notice="timeout.notice" :server-copy="timeout.serverCopy" @save="saveTimeout" @reload="reload(timeout)" @confirm="timeout.confirmSave" @adopt="timeout.adoptServer" /></section>
    </div>
    <section v-show="section === 'filter'" class="setting-section"><h2>{{ t('settingsDesk.filterTitle') }}</h2><p class="muted">{{ t('settingsDesk.filterHint') }}</p><fieldset v-if="filter.saved" :disabled="filter.busy || filter.accepted"><FilterEditor v-model="filter.draft.spec.conditions" :disabled="filter.busy || filter.accepted" @invalid="filterInvalid = $event" /><label class="settings-check"><input v-model="filter.draft.empty_fallback_pass" type="checkbox">{{ t('settingsDesk.fallback') }}</label></fieldset><EndpointStatus :loaded="!!filter.saved" :dirty="filter.dirty" :busy="filter.busy" :accepted="filter.accepted" :error="filter.error" :notice="filter.notice" :server-copy="filter.serverCopy" :invalid="filterInvalid" @save="saveFilter" @reload="reload(filter)" @confirm="filter.confirmSave" @adopt="filter.adoptServer" /></section>
    <section v-show="section === 'security'" class="setting-section security-section"><h2>{{ t('settingsDesk.securityTitle') }}</h2><p v-if="security.error" role="alert" class="field-error">{{ t(`settingsDesk.errors.${security.error}`) }}</p><p v-if="security.notice && !security.dirty" role="status">{{ t(`settingsDesk.notices.${security.notice}`) }}</p><p class="muted">{{ t(security.busy ? 'settingsDesk.busy' : security.dirty ? 'settingsDesk.draft' : security.saved ? 'settingsDesk.saved' : 'settingsDesk.unknown') }}</p>
      <dl v-if="security.saved" class="settings-facts"><div><dt>{{ t('settingsDesk.adminMode') }}</dt><dd>{{ t(`settingsDesk.${security.saved.admin_mode}`) }}</dd></div><div><dt>{{ t('settingsDesk.exportMode') }}</dt><dd>{{ t(`settingsDesk.${security.saved.export_mode}`) }}</dd></div></dl><p v-if="security.saved">{{ t(security.saved.token_configured ? 'settingsDesk.tokenConfigured' : 'settingsDesk.tokenMissing') }}</p>
      <fieldset v-if="security.saved" :disabled="security.busy || session.pending.value"><label class="settings-check"><input v-model="security.admin" type="checkbox">{{ t('settingsDesk.adminProtection') }}</label><label class="settings-check"><input v-model="security.exports" type="checkbox">{{ t('settingsDesk.exportProtection') }}</label><p v-if="!security.exports" class="text-caution">{{ t('settingsDesk.publicWarning') }}</p><UiButton variant="primary" @click="beginSecurity('switches')">{{ t('settingsDesk.save') }}</UiButton><label>{{ t('settingsDesk.token') }}<input v-model="security.replacement" type="password" autocomplete="new-password" spellcheck="false"></label><div class="settings-actions"><UiButton @click="beginSecurity('token')">{{ t('settingsDesk.saveToken') }}</UiButton><UiButton @click="beginSecurity('clear')">{{ t('settingsDesk.clearToken') }}</UiButton></div></fieldset>
      <div v-if="session.knownToken.value" class="known-token"><label>{{ t('settingsDesk.knownToken') }}<input :type="security.reveal ? 'text' : 'password'" :value="session.knownToken.value" readonly autocomplete="off" spellcheck="false"></label><UiButton @click="security.reveal = !security.reveal">{{ t(security.reveal ? 'settingsDesk.hide' : 'settingsDesk.show') }}</UiButton></div><p v-else class="muted">{{ t('settingsDesk.cookieOnly') }}</p>
      <div class="settings-actions"><UiButton :disabled="security.busy" @click="security.testConnection">{{ t('settingsDesk.test') }}</UiButton><UiButton :disabled="security.busy" @click="reload(security)">{{ t('settingsDesk.reload') }}</UiButton></div><p role="status">{{ t(`settingsDesk.connectionResult.${security.connection}`) }}</p>
    </section>
    <section v-show="section === 'appearance'" class="setting-section"><h2>{{ t('settingsDesk.appearanceTitle') }}</h2><p class="muted">{{ t('settingsDesk.appearanceHint') }}</p><PreferenceControls /></section>
    <UiConfirm v-model:open="confirmSecurity" :title="t('settingsDesk.authChange')" :description="securityDescription" :busy="security.busy" @confirm="applySecurity"><p v-if="nonSecurityDirty" class="text-caution">{{ t('settingsDesk.authChangeHint') }}</p></UiConfirm>
  </WorkspacePage>
</template>
<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 24px; align-items: start; } .setting-section { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius-surface); padding: 20px; display: grid; gap: 16px; min-width: 0; } fieldset { border: 0; padding: 0; margin: 0; min-width: 0; display: grid; gap: 16px; } label { display: grid; gap: 8px; } .settings-check { display: flex; align-items: center; gap: 10px; } .settings-check input { width: 20px; min-height: 20px; flex-shrink: 0; } .settings-facts { display: grid; gap: 10px; } .settings-facts div { display: grid; grid-template-columns: minmax(90px, 1fr) minmax(0, 2fr); gap: 12px; } dt { color: var(--ink-muted); } dd { overflow-wrap: anywhere; } .schedule-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(100px, 160px); gap: 16px; align-items: center; } .settings-actions { display: flex; flex-wrap: wrap; gap: 8px; } .known-token { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 12px; align-items: end; } .security-section { max-width: 800px; } summary { min-height: 40px; cursor: pointer; } @media(max-width: 1000px) { .settings-grid { grid-template-columns: 1fr; } } @media(max-width: 767px) { .setting-section { padding: 16px; } .schedule-row { grid-template-columns: minmax(0, 1fr) 110px; gap: 8px; } }
</style>
