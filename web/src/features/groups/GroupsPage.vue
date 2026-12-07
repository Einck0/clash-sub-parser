<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiConfirm from '../../shared/ui/UiConfirm.vue'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import { useInlineEditorFocus } from '../../shared/forms/useInlineEditorFocus'
import SourcePipeline from './SourcePipeline.vue'
import { useGroupDesk } from './useGroupDesk'
import { useDraftPreview } from './useDraftPreview'
import { validGroup, type Group } from './groupModel'
const { t } = useI18n()
const desk = useGroupDesk()
// The UI lock covers both acknowledged writes and transport-unknown outcomes.
const { search, page, pageSize, list, open, loading, loaded, busy, identity, draft, dirty, error, pending: accepted, manualRequired, readReady, verification, confirmed } = desk
const guard = useLeaveGuard(dirty)
const workspaceAction = ref<InstanceType<typeof UiButton>>()
const readResultAction = ref<InstanceType<typeof UiButton>>()
const { heading: editorHeading, enter: enterEditor } = useInlineEditorFocus(open, () => workspaceAction.value?.$el as HTMLElement | undefined)
const target = ref('mihomo')
const preview = useDraftPreview(() => open.value && loaded.value && !loading.value ? draft.value : null, () => identity.value, () => target.value)
const deleting = ref<Group | null>(null)
const deleteOrigin = ref<HTMLElement>()
function requestDelete(group: Group, event: Event) {
  deleteOrigin.value = event.currentTarget as HTMLElement
  deleting.value = group
}
const canSave = computed(() => validGroup(draft.value) && loaded.value && !loading.value && !busy.value && !accepted.value)
watch(search, () => { page.value = 1 })
async function edit(id?: string, event?: Event) {
  if (busy.value || accepted.value || !guard.confirm()) return
  const reading = desk.edit(id)
  await enterEditor(event)
  await reading
}
function close() { if (!busy.value && !accepted.value && guard.confirm()) desk.reset() }
async function remove() { if (!deleting.value) return; await desk.remove(deleting.value); if (!error.value || accepted.value) deleting.value = null }
</script>
<template>
  <WorkspacePage :description="t('groupDesk.intro')">
    <section v-show="!open" class="group-workspace">
      <div class="group-toolbar"><label>{{ t('groupDesk.search') }}<input v-model="search" type="search" /></label><UiButton ref="workspaceAction" variant="primary" :disabled="busy || accepted" @click="edit(undefined, $event)">{{ t('groupDesk.create') }}</UiButton><UiButton :disabled="list.isFetching.value || busy" @click="list.refetch()">{{ t('groupDesk.refresh') }}</UiButton></div>
      <QueryState :pending="list.isPending.value" :fetching="list.isFetching.value" :error="list.isError.value" :has-data="!!list.data.value" :empty="list.data.value?.total === 0" @retry="list.refetch()">
        <ul class="group-list">
          <li v-for="group in list.data.value?.items" :key="group.id" class="group-row">
            <div><h2>{{ group.name }}</h2><p class="muted">{{ t(`groupDesk.types.${group.group_type}`) }} · {{ t('groupDesk.order', { n: group.position }) }} · {{ t('groupDesk.revision', { n: group.revision }) }}</p><p class="muted">{{ t('groupDesk.sourceCount', { n: group.sources.length }) }} · {{ group.inherit_global_filter ? t('groupDesk.inherited') : t('groupDesk.independent') }}</p></div>
            <div class="group-actions"><UiButton :disabled="busy || accepted" @click="edit(group.id, $event)">{{ t('groupDesk.edit') }}</UiButton><UiButton :disabled="busy || accepted" @click="requestDelete(group, $event)">{{ t('groupDesk.delete') }}</UiButton></div>
          </li>
        </ul>
      </QueryState>
      <nav class="group-pagination" :aria-label="t('groupDesk.pagination')"><UiButton :disabled="page <= 1 || list.isFetching.value" @click="page--">{{ t('groupDesk.previous') }}</UiButton><span>{{ t('groupDesk.page', { n: page }) }}<template v-if="list.data.value"> · {{ t('groupDesk.total', { n: list.data.value.total }) }}</template></span><UiButton :disabled="!list.data.value || page * pageSize >= list.data.value.total || list.isFetching.value" @click="page++">{{ t('groupDesk.next') }}</UiButton></nav>
    </section>
    <section v-if="open" class="group-editor" :aria-busy="loading">
      <div class="editor-heading"><div><h2 ref="editorHeading" tabindex="-1">{{ identity.id ? t('groupDesk.edit') : t('groupDesk.create') }}</h2><p class="muted">{{ identity.id ? t('groupDesk.revision', { n: identity.revision }) : t('groupDesk.unsaved') }} · {{ dirty ? t('groupDesk.dirty') : t('groupDesk.clean') }}</p></div><UiButton :disabled="busy || accepted" @click="close">{{ t('groupDesk.back') }}</UiButton></div>
      <p v-if="loading" role="status">{{ t('groupDesk.loading') }}</p>
      <template v-else-if="loaded">
        <form class="editor-form" @submit.prevent="desk.save()">
          <fieldset :disabled="busy || accepted" class="definition">
            <label>{{ t('groupDesk.name') }}<input v-model="draft.name" required autocomplete="off" /></label>
            <label>{{ t('groupDesk.type') }}<select v-model="draft.group_type"><option v-for="type in ['select', 'urltest', 'fallback', 'loadbalance']" :key="type" :value="type">{{ t(`groupDesk.types.${type}`) }}</option></select></label>
            <label>{{ t('groupDesk.position') }}<input v-model.number="draft.position" type="number" min="0" step="1" required /></label>
            <template v-if="draft.group_type === 'urltest'"><label>{{ t('groupDesk.interval') }}<input v-model.number="draft.urltest_interval" type="number" min="1" step="1" required /></label><label>{{ t('groupDesk.tolerance') }}<input v-model.number="draft.urltest_tolerance" type="number" min="0" step="1" required /></label></template>
            <label class="check-label"><input v-model="draft.inherit_global_filter" type="checkbox" />{{ t('groupDesk.inherit') }}</label>
            <label class="check-label"><input v-model="draft.empty_fallback_pass" type="checkbox" />{{ t('groupDesk.fallback') }}</label>
            <p class="muted wide">{{ t('groupDesk.fallbackNote') }}</p>
          </fieldset>
          <SourcePipeline v-model="draft.sources" :group-id="identity.id" :disabled="busy || accepted" />
          <div class="save-bar"><UiButton type="submit" variant="primary" :busy="busy" :disabled="!canSave">{{ t('groupDesk.save') }}</UiButton><span class="muted">{{ validGroup(draft) ? t('groupDesk.saveNote') : t('groupDesk.incomplete') }}</span></div>
        </form>
        <section class="draft-preview" :aria-busy="preview.pending.value">
          <div class="preview-heading"><div><h2>{{ t('groupDesk.preview') }}</h2><p class="muted">{{ t('groupDesk.previewNote') }}</p></div><label>{{ t('groupDesk.target') }}<select v-model="target"><option v-for="item in ['mihomo', 'singbox', 'surge', 'qx']" :key="item">{{ item }}</option></select></label><UiButton :disabled="!validGroup(draft) || preview.pending.value" @click="preview.run()">{{ t('groupDesk.previewAgain') }}</UiButton></div>
          <p v-if="preview.pending.value" role="status">{{ t('groupDesk.previewLoading') }}</p>
          <p v-else-if="preview.error.value" role="alert" class="field-error">{{ t(`groupDesk.errors.${preview.error.value}`) }}</p>
          <template v-else-if="preview.result.value">
            <dl class="preview-counts"><div v-for="metric in ['candidate_count', 'member_count', 'node_count', 'excluded_count'] as const" :key="metric"><dt>{{ t(`groupDesk.metrics.${metric}`) }}</dt><dd>{{ preview.result.value[metric] }}</dd></div></dl>
            <ol class="member-list"><li v-for="(member, index) in preview.result.value.members" :key="`${member.kind}:${member.node_logical_id || member.group_id || member.builtin_name}:${index}`"><span>{{ member.display_name || member.builtin_name || member.node_logical_id || member.group_id }}</span><small class="muted">{{ t(`groupDesk.memberKinds.${member.kind}`) }}</small></li></ol>
            <p v-if="!preview.result.value.members.length" class="muted">{{ t('groupDesk.noMembers') }}</p>
            <ul class="diagnostics"><li v-for="(diagnostic, index) in preview.result.value.diagnostics" :key="index" :class="diagnostic.severity === 'error' ? 'field-error' : 'text-caution'"><strong>{{ t(`groupDesk.severity.${diagnostic.severity}`) }}</strong> · {{ diagnostic.code }}<template v-if="diagnostic.excluded_count !== undefined"> · {{ diagnostic.excluded_count }}</template></li></ul>
            <ul v-if="preview.result.value.exclusion_summary" class="diagnostics"><li v-for="(count, code) in preview.result.value.exclusion_summary" :key="code">{{ code }} · {{ count }}</li></ul>
          </template>
          <p v-else class="muted">{{ t('groupDesk.previewIncomplete') }}</p>
        </section>
      </template>
    </section>
    <div class="group-feedback" aria-live="polite"><p v-if="error" :class="accepted || error === 'reviewed' ? 'text-caution' : 'field-error'">{{ t(`groupDesk.errors.${error}`) }}</p><p v-if="confirmed">{{ t('groupDesk.confirmed') }}</p><UiButton v-if="accepted" ref="readResultAction" :busy="busy" @click="desk.reconcile()">{{ t('groupDesk.readAgain') }}</UiButton><UiButton v-else-if="error === 'readFailed'" :disabled="busy" @click="edit(identity.id)">{{ t('groupDesk.retry') }}</UiButton><UiButton v-else-if="error === 'conflict' && identity.id" :disabled="busy" @click="edit(identity.id)">{{ t('groupDesk.reloadDraft') }}</UiButton></div>
    <section v-if="accepted && manualRequired" class="draft-preview">
      <h2>{{ t('groupDesk.reconcileTitle') }}</h2><p>{{ t('groupDesk.reconcileNote') }}</p>
      <pre v-if="readReady">{{ JSON.stringify(verification, null, 2) }}</pre>
      <UiButton :disabled="busy || !readReady" @click="desk.finishReconciliation()">{{ t('groupDesk.finishReview') }}</UiButton>
    </section>
    <UiConfirm :open="!!deleting" :return-focus="{ origin: deleteOrigin, fallback: accepted ? readResultAction?.$el : workspaceAction?.$el }" :title="t('groupDesk.delete')" :description="t('groupDesk.deletePrompt', { name: deleting?.name })" :busy="busy" :confirm-label="t('groupDesk.delete')" @update:open="!$event && (deleting = null)" @confirm="remove" />
  </WorkspacePage>
</template>
<style scoped>
.group-workspace, .group-editor, .editor-form { display: grid; gap: 20px; min-width: 0; }
.group-toolbar, .group-actions, .group-pagination, .editor-heading, .preview-heading, .save-bar { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
.group-toolbar { align-items: end; }
.group-toolbar label { flex: 1 1 240px; }
.group-list { list-style: none; padding: 0; margin: 0; border-top: 1px solid var(--line); }
.group-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; border-bottom: 1px solid var(--line); padding: 16px 0; }
.group-row > div:first-child { min-width: 0; overflow-wrap: anywhere; }
.group-actions { flex-shrink: 0; }
.group-pagination { justify-content: end; font-variant-numeric: tabular-nums; }
.editor-heading > div, .preview-heading > div { flex: 1 1 220px; }
.definition { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 220px), 1fr)); gap: 16px; padding: 20px; margin: 0; border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); min-width: 0; }
label { display: grid; gap: 4px; min-width: 0; }
.check-label { display: flex; align-items: center; gap: 10px; }
.check-label input { width: 20px; min-height: 20px; flex-shrink: 0; accent-color: var(--accent); }
.wide { grid-column: 1 / -1; }
.save-bar { position: sticky; bottom: 12px; z-index: 2; padding: 12px; border: 1px solid var(--line); border-radius: var(--radius-control); background: var(--surface); }
.draft-preview { min-width: 0; display: grid; gap: 16px; padding: 20px; border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); }
.preview-counts { display: grid; grid-template-columns: repeat(4, 1fr); gap: 12px; }
.preview-counts dt { color: var(--ink-muted); }
.preview-counts dd { font-size: 24px; font-variant-numeric: tabular-nums; }
.member-list { padding-left: 24px; margin: 0; max-height: 400px; overflow: auto; }
.member-list li { padding: 5px; overflow-wrap: anywhere; }
.member-list small { margin-left: 12px; }
.draft-preview pre { overflow: auto; max-height: 320px; white-space: pre-wrap; overflow-wrap: anywhere; }
.diagnostics { margin: 0; padding-left: 20px; overflow-wrap: anywhere; }
.group-feedback { min-height: 48px; display: grid; gap: 8px; }
.group-feedback > .button { justify-self: start; }
@media (max-width: 767px) { .save-bar { bottom: calc(var(--dock-height) + 8px); } .group-row { align-items: start; flex-direction: column; } .preview-counts { grid-template-columns: repeat(2, 1fr); } .definition, .draft-preview { padding: 16px; } }
</style>
