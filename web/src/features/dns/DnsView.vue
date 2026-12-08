<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { ArrowPathIcon, EyeIcon, XMarkIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import { useDnsDraft } from './useDnsDraft'
import { DNS_COMMON_FIELDS, DNS_RESOLVER_FIELDS, DNS_BEHAVIOR_FIELDS, DNS_ADVANCED_GROUPS, getUnknownKeys, matchesDnsField } from './dnsFields'
import DnsFieldControl from './DnsFieldControl.vue'
import DnsConflictPanel from './DnsConflictPanel.vue'
import { dnsApplicationState, probeDiagnosticField, probeDiagnosticMessage } from './dnsProbe'
import { displayDnsValue } from './dnsWorkspace'

const {
  settings, enabled, raw, draft, mode, loading, saving, saveNeedsConfirmation, saveConflict,
  serverSnapshot, conflictChoices, comparing, rebasing, localDocument, draftChanges, conflictChanges,
  unresolvedConflicts, canRebase, previewing, busy, previewYaml, previewProbe, isPreviewStale,
  error, notice, fieldErrors, invalidMappingInputs, pendingListInputs, hasPendingListInputs,
  hasValidationErrors, dirty, addListItem, removeListItem, moveListItem, pasteListItems,
  setListText, setPendingListInput, setYamlMappingText, setString, setBool, removeKey, onRawInput,
  dismissPreview, load, preview, switchMode, save, compareServer, chooseConflict, rebaseDraft,
} = useDnsDraft()
const viewElement = ref<HTMLElement | null>(null)
const fieldSearch = ref('')
const commonSections = [
  { id: 'resolvers', titleZh: '解析服务器', titleEn: 'Resolvers', fields: DNS_RESOLVER_FIELDS },
  { id: 'behavior', titleZh: '解析方式', titleEn: 'Resolution behavior', fields: DNS_BEHAVIOR_FIELDS },
]
const matchingFieldCount = computed(() => [...DNS_COMMON_FIELDS, ...DNS_ADVANCED_GROUPS.flatMap(group => group.fields)]
  .filter(field => matchesDnsField(field, fieldSearch.value)).length)
const unknownKeys = computed(() => getUnknownKeys(draft.value))
const applicationState = computed(() => dnsApplicationState(settings.value?.probe, settings.value?.revision))
const previewLimited = computed(() => !isPreviewStale.value && ['invalid', 'unsupported', 'unavailable'].includes(previewProbe.value?.state || ''))
const savedDiagnostics = computed(() => applicationState.value.limited ? settings.value?.probe?.diagnostics?.slice(0, 64) || [] : [])
const previewDiagnostics = computed(() => previewLimited.value ? previewProbe.value?.diagnostics?.slice(0, 64) || [] : [])
const pendingFields = computed(() => DNS_COMMON_FIELDS.filter(field => pendingListInputs.value[field.key]?.trim()))
const saveState = computed(() => saving.value ? uiText('保存中…', 'Saving…')
  : saveNeedsConfirmation.value ? uiText('保存尚未确认，请重新读取确认', 'Save not confirmed. Read back to confirm.')
  : saveConflict.value ? uiText('其他位置已修改，请比较后再保存', 'Changed elsewhere. Compare before saving.')
  : dirty.value ? uiText('未保存', 'Unsaved')
  : settings.value?.source === 'default' ? uiText('使用默认配置，尚未保存', 'Using defaults, not saved yet')
  : uiText('已保存', 'Saved'))
async function clearPreview() {
  dismissPreview()
  await nextTick()
  const trigger = viewElement.value?.querySelector<HTMLButtonElement>('[data-testid="dns-preview-btn"]')
  if (trigger && !trigger.disabled) trigger.focus({ preventScroll: true })
  else viewElement.value?.focus({ preventScroll: true })
}
async function reviewPendingEntries() {
  if (mode.value === 'visual') fieldSearch.value = ''
  await nextTick()
  const firstKey = Object.keys(pendingListInputs.value).find(key => pendingListInputs.value[key].trim())
  const inputs = viewElement.value?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>('[data-pending-field]')
  Array.from(inputs || []).find(input => input.dataset.pendingField === firstKey)?.focus()
}
async function clearPendingEntry(key: string) {
  setPendingListInput(key, '')
  await nextTick()
  const target = viewElement.value?.querySelector<HTMLElement>('[data-testid="dns-raw-pending-inputs"] [data-pending-field]')
    || viewElement.value?.querySelector<HTMLElement>('[data-testid="dns-raw-editor"]')
  target?.focus({ preventScroll: true })
}
async function runWithFocus(action: () => Promise<void>, target: string) {
  await action()
  await nextTick()
  const destination = viewElement.value?.querySelector<HTMLElement>(error.value ? '[data-testid="dns-error"]' : target)
    || viewElement.value?.querySelector<HTMLElement>('[data-testid="dns-notice"]')
  if (destination?.tagName === 'DETAILS') (destination as HTMLDetailsElement).open = true
  destination?.focus({ preventScroll: true })
}
async function onModeKey(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const next = event.key === 'Home' ? 'visual' : event.key === 'End' ? 'raw' : mode.value === 'visual' ? 'raw' : 'visual'
  await switchMode(next)
  await nextTick()
  viewElement.value?.querySelector<HTMLButtonElement>(`[data-testid="dns-${mode.value}-tab"]`)?.focus()
}
onMounted(() => { void load(true) })
</script>

<template>
  <section ref="viewElement" tabindex="-1" class="csp-workspace space-y-4 min-w-0" data-testid="dns-view" :aria-label="uiText('DNS 配置', 'DNS configuration')">
    <PageToolbar :title="uiText('DNS', 'DNS')" :description="uiText('设置解析服务器与分流。保存后会应用于新获取的客户端配置。', 'Configure resolvers and DNS routing. Saved changes apply to newly fetched client configurations.')">
      <template #actions>
        <button type="button" class="csp-btn-subtle btn btn-sm h-8 min-h-8 gap-1.5" :disabled="busy" data-testid="dns-reload" @click="load()"><ArrowPathIcon class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />{{ uiText('重新读取', 'Reload') }}</button>
      </template>
    </PageToolbar>
    <div v-if="loading && !settings" class="space-y-3" role="status"><div class="skeleton h-12" /><div class="skeleton h-64" /><span class="sr-only">{{ uiText('读取 DNS 配置…', 'Loading DNS configuration…') }}</span></div>
    <div v-if="error" data-testid="dns-error" role="alert" tabindex="-1" class="alert alert-error flex flex-wrap items-start text-sm"><span class="flex-1 min-w-0 break-words">{{ displayText(error) }}</span><button v-if="!settings" type="button" data-testid="dns-error-retry" class="btn btn-sm btn-outline" :disabled="busy" @click="load()">{{ uiText('重试读取', 'Retry loading') }}</button></div>
    <template v-if="settings">
      <div class="csp-savebar" data-testid="dns-toolbar">
        <div class="flex flex-wrap items-center gap-3 min-w-0">
          <label class="flex items-center gap-2 text-sm" data-testid="dns-enabled-label"><input v-model="enabled" type="checkbox" class="toggle toggle-primary toggle-sm" :disabled="busy" data-testid="dns-enabled" />{{ uiText('启用 DNS', 'Enable DNS') }}</label>
          <span data-testid="dns-workspace-status" class="text-xs" :class="dirty || saveNeedsConfirmation || saveConflict ? 'text-warning' : 'text-base-content/70'" role="status" tabindex="-1"><span v-if="!dirty && !saveNeedsConfirmation && !saveConflict" data-testid="dns-clean-badge">{{ saveState }}</span><span v-else>{{ saveState }}</span></span>
          <span v-if="dirty" data-testid="dns-dirty-badge" class="badge badge-warning badge-sm">{{ uiText('未保存', 'Unsaved') }}</span>
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="csp-btn-subtle btn btn-sm h-8 min-h-8 gap-1.5" data-testid="dns-preview-btn" :disabled="busy || hasValidationErrors || hasPendingListInputs || !!localDocument.error" @click="runWithFocus(preview, '[data-testid=dns-preview-section]')"><EyeIcon class="w-3.5 h-3.5" />{{ previewing ? uiText('校验中…', 'Validating…') : uiText('校验与预览', 'Validate & preview') }}</button>
          <button type="button" class="btn btn-primary btn-sm h-8 min-h-8" data-testid="dns-save" :disabled="busy || saveConflict || (!saveNeedsConfirmation && (hasValidationErrors || hasPendingListInputs || !!localDocument.error))" @click="runWithFocus(save, '[data-testid=dns-notice]')">{{ saving ? uiText('保存中…', 'Saving…') : saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save') : uiText('保存 DNS', 'Save DNS') }}</button>
        </div>
      </div>
      <div v-if="saveNeedsConfirmation || saveConflict" class="flex flex-wrap items-center gap-3 text-sm" role="status" data-testid="dns-save-state"><p>{{ saveState }}</p><button type="button" class="btn btn-sm btn-outline" :disabled="busy" data-testid="dns-error-retry" @click="saveNeedsConfirmation ? save() : compareServer()">{{ saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save') : uiText('比较并恢复编辑', 'Compare and recover editing') }}</button></div>
      <p v-if="!dirty && !saveNeedsConfirmation && !saveConflict" data-testid="dns-application-status" role="status" class="text-sm" :class="applicationState.applied ? 'text-success' : applicationState.limited ? 'text-warning' : 'text-base-content/70'">{{ applicationState.message }}</p>
      <ul v-if="!dirty && !saveNeedsConfirmation && !saveConflict && savedDiagnostics.length" data-testid="dns-application-diagnostics" class="text-sm space-y-1 list-disc pl-4"><li v-for="(diagnostic, index) in savedDiagnostics" :key="index" class="break-words [overflow-wrap:anywhere]">{{ probeDiagnosticField(diagnostic.field) }}: {{ probeDiagnosticMessage(diagnostic.code) }}</li></ul>
      <p v-if="notice" data-testid="dns-notice" role="status" tabindex="-1" class="text-sm text-success">{{ notice }}</p>
      <p v-if="!enabled" data-testid="dns-disabled-notice" class="text-sm text-base-content/70">{{ dirty ? uiText('尚未保存：保存后，客户端配置将停用 DNS。现有内容仍保留。', 'Unsaved: saving will disable DNS in client exports. Your settings are retained.') : uiText('客户端配置中的 DNS 已停用，内容仍保留；不会更改服务器的 DNS。', 'DNS is disabled in client configuration; its settings are retained and server DNS is unchanged.') }}</p>
      <div v-if="hasPendingListInputs" role="status" class="alert alert-warning text-sm" data-testid="dns-pending-inputs"><span>{{ uiText('有尚未添加的地址。先添加或清空，再校验、保存。', 'Some addresses have not been added. Add or clear them before validating or saving.') }}</span><button type="button" class="btn btn-sm btn-ghost" data-testid="dns-review-pending" @click="reviewPendingEntries">{{ uiText('查看待添加内容', 'Review pending entries') }}</button></div>
      <div v-if="mode === 'raw' && hasPendingListInputs" class="space-y-3" data-testid="dns-raw-pending-inputs" role="group" :aria-label="uiText('待添加的 DNS 条目', 'Pending DNS entries')">
        <div v-for="field in pendingFields" :key="field.key" class="space-y-1">
          <label :for="`dns-pending-${field.key}`" class="text-sm">{{ uiText(field.labelZh, field.labelEn) }} · {{ uiText('待添加', 'Not yet added') }}</label>
          <textarea :id="`dns-pending-${field.key}`" :value="pendingListInputs[field.key]" rows="2" class="textarea textarea-bordered w-full" :disabled="busy" :data-pending-field="field.key" :data-testid="`dns-pending-input-${field.key}`" @input="setPendingListInput(field.key, ($event.target as HTMLTextAreaElement).value)" />
          <button type="button" class="btn btn-sm btn-ghost" :disabled="busy" :data-testid="`dns-clear-pending-${field.key}`" :aria-label="uiText('清空待添加条目：', 'Clear pending entries: ') + uiText(field.labelZh, field.labelEn)" @click="clearPendingEntry(field.key)">{{ uiText('清空', 'Clear') }}</button>
        </div>
      </div>
      <DnsConflictPanel v-if="saveConflict || serverSnapshot" :base-revision="settings.revision" :server-revision="serverSnapshot?.revision" :changes="conflictChanges" :choices="conflictChoices" :unresolved="unresolvedConflicts" :local-error="localDocument.error" :blocked-inputs="hasPendingListInputs || hasValidationErrors" :busy="busy" :comparing="comparing" :rebasing="rebasing" :can-rebase="canRebase" @compare="compareServer" @choose="chooseConflict" @rebase="runWithFocus(rebaseDraft, '[data-testid=dns-draft-changes]')" />
      <div class="flex flex-wrap items-end justify-between gap-3 border-b border-[var(--csp-border)] pb-2.5">
        <div class="csp-tabs" role="tablist" :aria-label="uiText('DNS 编辑方式', 'DNS editor mode')" @keydown="onModeKey">
          <button id="dns-visual-tab" type="button" role="tab" aria-controls="dns-visual-panel" :aria-selected="mode === 'visual'" :tabindex="mode === 'visual' ? 0 : -1" class="csp-tab" :class="{ 'csp-tab-active': mode === 'visual' }" data-testid="dns-visual-tab" :disabled="busy" @click="switchMode('visual')">{{ uiText('可视编辑', 'Visual editor') }}</button>
          <button id="dns-raw-tab" type="button" role="tab" aria-controls="dns-raw-panel" :aria-selected="mode === 'raw'" :tabindex="mode === 'raw' ? 0 : -1" class="csp-tab" :class="{ 'csp-tab-active': mode === 'raw' }" data-testid="dns-raw-tab" :disabled="busy" @click="switchMode('raw')">YAML</button>
        </div>
        <label v-if="mode === 'visual'" class="flex flex-col gap-1 text-[11px] font-medium text-[var(--csp-text-muted)] min-w-48 sm:w-72">{{ uiText('查找配置项', 'Find a setting') }}<input v-model="fieldSearch" type="search" class="input input-sm h-8 w-full" data-testid="dns-field-search" :placeholder="uiText('名称、地址类型或用途', 'Name, address type or purpose')" /></label>
      </div>
      <div v-if="mode === 'visual'" id="dns-visual-panel" role="tabpanel" aria-labelledby="dns-visual-tab" class="space-y-4" data-testid="dns-visual-panel">
        <p v-if="fieldSearch && !matchingFieldCount" class="text-sm text-base-content/70" data-testid="dns-field-search-empty">{{ uiText('没有匹配项，请更换关键词。', 'No matching settings. Try another search.') }}</p>
        <div v-show="DNS_COMMON_FIELDS.some(field => matchesDnsField(field, fieldSearch) || fieldErrors[field.key])" class="grid grid-cols-1 xl:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)] gap-5" data-testid="dns-common-section">
          <section v-for="section in commonSections" :key="section.id" v-show="section.fields.some(field => matchesDnsField(field, fieldSearch) || fieldErrors[field.key])" class="min-w-0 space-y-3" :data-testid="`dns-${section.id}-section`">
            <h2 class="csp-section-title">{{ uiText(section.titleZh, section.titleEn) }}</h2>
            <template v-for="field in section.fields" :key="field.key">
              <DnsFieldControl v-show="matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key])" :field="field" :draft="draft" :field-error="fieldErrors[field.key]" :invalid-mapping-input="invalidMappingInputs[field.key]" :pending-list-input="pendingListInputs[field.key]" :disabled="busy" @pending-list-input="setPendingListInput" @update-list="setListText" @add-list-item="addListItem" @remove-list-item="removeListItem" @move-list-item="moveListItem" @paste-list-items="pasteListItems" @update-scalar="setString" @update-bool="setBool" @update-yaml="setYamlMappingText" @remove-key="removeKey" />
            </template>
          </section>
        </div>
        <section class="space-y-3" data-testid="dns-advanced-section">
          <details v-for="group in DNS_ADVANCED_GROUPS" :key="group.id" class="csp-section" :open="!!fieldSearch || group.fields.some(field => Boolean(fieldErrors[field.key]))">
            <summary class="cursor-pointer text-sm font-semibold" :data-testid="`dns-group-toggle-${group.id}`">{{ uiText(group.titleZh, group.titleEn) }}</summary>
            <div class="grid grid-cols-1 lg:grid-cols-2 gap-4 pt-4" :data-testid="`dns-group-content-${group.id}`">
              <template v-for="field in group.fields" :key="field.key"><DnsFieldControl v-show="matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key])" :field="field" :draft="draft" :field-error="fieldErrors[field.key]" :invalid-mapping-input="invalidMappingInputs[field.key]" :pending-list-input="pendingListInputs[field.key]" :disabled="busy" @pending-list-input="setPendingListInput" @update-list="setListText" @add-list-item="addListItem" @remove-list-item="removeListItem" @move-list-item="moveListItem" @paste-list-items="pasteListItems" @update-scalar="setString" @update-bool="setBool" @update-yaml="setYamlMappingText" @remove-key="removeKey" /></template>
            </div>
          </details>
        </section>
        <p v-if="unknownKeys.length" data-testid="dns-unknown-keys" class="text-xs text-base-content/70">{{ uiText('其他配置项已保留，可在 YAML 中编辑：', 'Additional settings are preserved. Edit them in YAML: ') }}{{ unknownKeys.join(', ') }}</p>
      </div>
      <div v-else id="dns-raw-panel" role="tabpanel" aria-labelledby="dns-raw-tab" data-testid="dns-raw-panel" class="space-y-3"><label for="dns-raw-editor" class="text-sm font-medium">{{ uiText('DNS 配置（YAML）', 'DNS configuration (YAML)') }}</label><textarea id="dns-raw-editor" :value="raw" :disabled="busy" class="textarea w-full min-h-[28rem] font-mono text-sm leading-relaxed" spellcheck="false" data-testid="dns-raw-editor" @input="onRawInput(($event.target as HTMLTextAreaElement).value)" /><p v-if="localDocument.error" role="alert" class="text-error text-sm">{{ localDocument.error }}</p></div>
      <details v-if="draftChanges.length" class="csp-section" data-testid="dns-draft-changes" tabindex="-1"><summary class="cursor-pointer text-sm font-medium">{{ uiText(`查看 ${draftChanges.length} 项未保存变更`, `Review ${draftChanges.length} unsaved changes`) }}</summary><div class="space-y-3 pt-3"><article v-for="change in draftChanges" :key="change.key" :data-testid="`dns-change-${change.key}`" class="space-y-1"><h3 class="font-semibold text-sm">{{ change.key }}</h3><div class="grid sm:grid-cols-2 gap-2 text-xs"><pre class="csp-code-preview">{{ displayDnsValue(change.base) }}</pre><pre class="csp-code-preview">{{ displayDnsValue(change.local) }}</pre></div></article></div></details>
      <section v-if="previewYaml" class="csp-section space-y-3" data-testid="dns-preview-section" tabindex="-1">
        <header class="flex flex-wrap justify-between gap-2"><h2 class="text-sm font-semibold">{{ uiText('校验与导出预览', 'Validation & export preview') }}</h2><button type="button" class="btn btn-ghost btn-xs" :aria-label="uiText('关闭预览', 'Close preview')" data-testid="dns-close-preview" @click="clearPreview"><XMarkIcon class="w-4 h-4" /></button></header>
        <p data-testid="dns-preview-state" class="text-sm" :class="isPreviewStale ? 'text-warning' : 'text-base-content/70'"><span v-if="isPreviewStale" data-testid="dns-preview-status-stale">{{ uiText('内容已修改，请重新校验。此预览尚未保存。', 'Changed since validation. Validate again; this preview is not saved.') }}</span><span v-else data-testid="dns-preview-status-current">{{ uiText('配置校验完成，尚未保存。', 'Configuration validated, not saved.') }}</span></p>
        <pre class="csp-code-preview max-h-96" data-testid="dns-preview-yaml">{{ previewYaml }}</pre>
        <p v-if="previewLimited" data-testid="dns-preview-limitation" class="text-sm text-warning">{{ uiText('当前无法用于检测，仍可保存和导出。', 'Not usable for checks; you can still save and export.') }}</p>
        <ul v-if="previewDiagnostics.length" data-testid="dns-preview-diagnostics" class="text-sm space-y-1 list-disc pl-4"><li v-for="(diagnostic, index) in previewDiagnostics" :key="index" class="break-words [overflow-wrap:anywhere]">{{ probeDiagnosticField(diagnostic.field) }}: {{ probeDiagnosticMessage(diagnostic.code) }}</li></ul>
      </section>
    </template>
  </section>
</template>
