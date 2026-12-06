<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { ArrowPathIcon, EyeIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import { useDnsDraft } from './useDnsDraft'
import { dnsApplicationState, probeDiagnosticField, probeDiagnosticMessage } from './dnsProbe'
import DnsDraftEditor from './DnsDraftEditor.vue'
import DnsDraftReview from './DnsDraftReview.vue'
import DnsConflictPanel from './DnsConflictPanel.vue'

const state = useDnsDraft()
const {
  settings, enabled, loading, saving, saveNeedsConfirmation, saveConflict,
  serverSnapshot, conflictChoices, comparing, rebasing, localDocument, conflictChanges,
  unresolvedConflicts, canRebase, previewing, busy, error, notice, hasPendingListInputs,
  hasValidationErrors, dirty, dismissPreview, load, preview, save, compareServer, chooseConflict, rebaseDraft,
} = state
const viewElement = ref<HTMLElement | null>(null)
const applicationState = computed(() => dnsApplicationState(settings.value?.probe, settings.value?.revision))
const savedDiagnostics = computed(() => applicationState.value.limited ? settings.value?.probe?.diagnostics?.slice(0, 64) || [] : [])
const saveState = computed(() => saving.value ? uiText('保存中…', 'Saving…')
  : saveNeedsConfirmation.value ? uiText('保存尚未确认，请重新读取确认', 'Save not confirmed. Read back to confirm.')
  : saveConflict.value ? uiText('其他位置已修改，请比较后再保存', 'Changed elsewhere. Compare before saving.')
  : dirty.value ? uiText('未保存', 'Unsaved')
  : settings.value?.source === 'default' ? uiText('使用默认配置，尚未保存', 'Using defaults, not saved yet')
  : uiText('已保存', 'Saved'))
const draftBlocked = computed(() => hasValidationErrors.value || hasPendingListInputs.value || !!localDocument.value.error)
async function clearPreview() {
  dismissPreview()
  await nextTick()
  const trigger = viewElement.value?.querySelector<HTMLButtonElement>('[data-testid="dns-preview-btn"]')
  if (trigger && !trigger.disabled) trigger.focus({ preventScroll: true })
  else viewElement.value?.focus({ preventScroll: true })
}
async function runWithFocus(action: () => Promise<void>, target: string) {
  await action()
  await nextTick()
  const destination = viewElement.value?.querySelector<HTMLElement>(error.value ? '[data-testid="dns-error"]' : target)
    || viewElement.value?.querySelector<HTMLElement>('[data-testid="dns-notice"]')
  if (destination?.tagName === 'DETAILS') (destination as HTMLDetailsElement).open = true
  destination?.focus({ preventScroll: true })
}
onMounted(() => { void load(true) })
</script>

<template>
  <section ref="viewElement" tabindex="-1" class="csp-workspace space-y-4 min-w-0" data-testid="dns-view" :aria-label="uiText('DNS 配置', 'DNS configuration')">
    <PageToolbar :title="uiText('DNS', 'DNS')" :description="uiText('编辑草稿、校验并核对保存结果。配置用于新获取的客户端内容，不修改服务器 DNS。', 'Edit a draft, validate it and confirm the saved result. Changes affect newly fetched client configurations, not server DNS.')">
      <template #actions><button type="button" class="btn btn-ghost btn-sm gap-2" :disabled="busy" data-testid="dns-reload" @click="load()"><ArrowPathIcon class="w-4 h-4" :class="{ 'animate-spin': loading }" />{{ uiText('重新读取', 'Reload') }}</button></template>
    </PageToolbar>
    <div v-if="loading && !settings" class="space-y-3" role="status"><div class="skeleton h-12" /><div class="skeleton h-64" /><span class="sr-only">{{ uiText('读取 DNS 配置…', 'Loading DNS configuration…') }}</span></div>
    <div v-if="error" data-testid="dns-error" role="alert" tabindex="-1" class="alert alert-error flex flex-wrap items-start text-sm">
      <span class="flex-1 min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(error) }}</span>
      <button v-if="!settings" type="button" data-testid="dns-error-retry" class="btn btn-sm btn-outline" :disabled="busy" @click="load()">{{ uiText('重试读取', 'Retry loading') }}</button>
    </div>
    <template v-if="settings">
      <div class="csp-savebar" data-testid="dns-toolbar">
        <div class="flex flex-wrap items-center gap-3 min-w-0">
          <label class="flex items-center gap-2 text-sm" data-testid="dns-enabled-label"><input v-model="enabled" type="checkbox" class="toggle toggle-primary toggle-sm" :disabled="busy" data-testid="dns-enabled" />{{ uiText('启用 DNS', 'Enable DNS') }}</label>
          <span data-testid="dns-workspace-status" class="text-xs" :class="dirty || saveNeedsConfirmation || saveConflict ? 'text-warning' : 'text-base-content/70'" role="status" tabindex="-1"><span v-if="!dirty && !saveNeedsConfirmation && !saveConflict" data-testid="dns-clean-badge">{{ saveState }}</span><span v-else>{{ saveState }}</span></span>
          <span v-if="dirty" data-testid="dns-dirty-badge" class="badge badge-warning badge-sm">{{ uiText('未保存', 'Unsaved') }}</span>
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-sm btn-outline gap-2" data-testid="dns-preview-btn" :disabled="busy || draftBlocked" @click="runWithFocus(preview, '[data-testid=dns-preview-section]')"><EyeIcon class="w-4 h-4" />{{ previewing ? uiText('校验中…', 'Validating…') : uiText('校验与预览', 'Validate & preview') }}</button>
          <button type="button" class="btn btn-primary btn-sm" data-testid="dns-save" :disabled="busy || saveConflict || (!saveNeedsConfirmation && draftBlocked)" @click="runWithFocus(save, '[data-testid=dns-notice]')">{{ saving ? uiText('保存中…', 'Saving…') : saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save') : uiText('保存 DNS', 'Save DNS') }}</button>
        </div>
      </div>
      <section v-if="saveNeedsConfirmation || saveConflict" class="csp-section flex flex-wrap items-center gap-3 text-sm" role="status" data-testid="dns-save-state">
        <p>{{ saveState }}</p>
        <button type="button" class="btn btn-sm btn-outline" :disabled="busy" data-testid="dns-error-retry" @click="saveNeedsConfirmation ? runWithFocus(save, '[data-testid=dns-notice]') : runWithFocus(compareServer, '#dns-conflict-heading')">{{ saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save') : uiText('比较并恢复编辑', 'Compare and recover editing') }}</button>
      </section>
      <p v-if="!dirty && !saveNeedsConfirmation && !saveConflict" data-testid="dns-application-status" role="status" class="text-sm" :class="applicationState.applied ? 'text-success' : applicationState.limited ? 'text-warning' : 'text-base-content/70'">{{ applicationState.message }}</p>
      <ul v-if="!dirty && !saveNeedsConfirmation && !saveConflict && savedDiagnostics.length" data-testid="dns-application-diagnostics" class="text-sm space-y-1 list-disc pl-4"><li v-for="(diagnostic, index) in savedDiagnostics" :key="index" class="break-words [overflow-wrap:anywhere]">{{ probeDiagnosticField(diagnostic.field) }}: {{ probeDiagnosticMessage(diagnostic.code) }}</li></ul>
      <p v-if="notice" data-testid="dns-notice" role="status" tabindex="-1" class="text-sm text-success">{{ notice }}</p>
      <p v-if="!enabled" data-testid="dns-disabled-notice" class="text-sm text-base-content/70">{{ dirty ? uiText('尚未保存：保存后，客户端配置将停用 DNS。现有内容仍保留。', 'Unsaved: saving will disable DNS in client exports. Your settings are retained.') : uiText('客户端配置中的 DNS 已停用，内容仍保留；不会更改服务器的 DNS。', 'DNS is disabled in client configuration; its settings are retained and server DNS is unchanged.') }}</p>
      <DnsConflictPanel v-if="saveConflict || serverSnapshot" :base-revision="settings.revision" :server-revision="serverSnapshot?.revision" :changes="conflictChanges" :choices="conflictChoices" :unresolved="unresolvedConflicts" :local-error="localDocument.error" :blocked-inputs="hasPendingListInputs || hasValidationErrors" :busy="busy" :comparing="comparing" :rebasing="rebasing" :can-rebase="canRebase" @compare="runWithFocus(compareServer, '#dns-conflict-heading')" @choose="chooseConflict" @rebase="runWithFocus(rebaseDraft, '[data-testid=dns-draft-changes]')" />
      <div class="grid grid-cols-1 2xl:grid-cols-[minmax(0,2fr)_minmax(18rem,1fr)] gap-4 items-start min-w-0" data-testid="dns-workbench">
        <DnsDraftEditor :state="state" />
        <DnsDraftReview :state="state" @dismiss="clearPreview" />
      </div>
    </template>
  </section>
</template>
