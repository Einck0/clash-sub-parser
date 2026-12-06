<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiConfirm from '../../shared/ui/UiConfirm.vue'
import { useServices } from '../../shared/services'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import { createChainDesk, reference, type Binding, type Target } from './desk'
import EffectsLedger from './EffectsLedger.vue'
const { t } = useI18n(), { api, session } = useServices()
const model = createChainDesk(api), s = reactive(model), deleteOpen = ref(false)
const { confirm } = useLeaveGuard(model.dirty)
const unregister = session.registerCleanup(() => { model.clear(); deleteOpen.value = false })
onBeforeUnmount(() => { unregister(); model.clear() })
onMounted(() => { if (session.canRead.value) { void s.load(); void s.loadOptions(); void s.loadEffects() } })
const serverBinding = computed(() => s.compareCopy?.bindings.find(b => b.id === s.draft?.id))
function begin(value?: Binding) { if (confirm()) s.edit(value) }
function close() { if (confirm()) s.close() }
function options(type: Target) { return s.options?.[type === 'subscription' ? 'subscriptions' : type === 'node_group' ? 'groups' : 'nodes'] ?? [] }
function refLabel(type: Target, id: string) { const r = reference(type, id, s.options, s.optionsVerified); return `${r.name || '—'}${r.state === 'available' ? '' : ` · ${t(`chainDesk.${r.state}`)}`}` }
async function remove() { await s.save(true); deleteOpen.value = false }
</script>
<template>
  <WorkspacePage :description="t('chainDesk.intro')">
    <p class="muted">{{ t('chainDesk.priority') }}</p>
    <div class="chain-toolbar"><UiButton variant="primary" :disabled="!s.config || s.busy || s.accepted" @click="begin()">{{ t('chainDesk.create') }}</UiButton><UiButton :disabled="s.loading || s.busy" @click="s.load">{{ t('chainDesk.reload') }}</UiButton><UiButton :disabled="s.optionsLoading" @click="s.loadOptions">{{ t('chainDesk.retryOptions') }}</UiButton><UiButton :disabled="s.effectsLoading" @click="s.loadEffects">{{ t('chainDesk.retryEffects') }}</UiButton></div>
    <div class="chain-status" aria-live="polite"><p v-if="s.busy || s.loading">{{ t('chainDesk.busy') }}</p><p v-if="s.error" role="alert" class="field-error">{{ t(`chainDesk.errors.${s.error}`) }} <code>{{ s.errorCode }}</code></p><p v-if="s.notice">{{ t(`chainDesk.notices.${s.notice}`) }}</p><p v-if="s.optionsError" role="alert">{{ t('chainDesk.candidates') }}: {{ t('chainDesk.errors.failed') }}</p><p v-if="s.effectsError" role="alert">{{ t('chainDesk.savedEffects') }}: {{ t('chainDesk.errors.failed') }}</p></div>
    <div class="chain-workspace">
      <section class="chain-list"><h2>{{ t('chainDesk.title') }}</h2><p v-if="s.config && !s.config.bindings.length" class="muted">{{ t('chainDesk.noBindings') }}</p>
        <article v-for="binding in s.config?.bindings" :key="binding.id" class="binding-row"><div><p><span class="muted">{{ t(`chainDesk.${binding.target_type}`) }}</span> {{ refLabel(binding.target_type, binding.target_id) }}</p><p>→ {{ refLabel(binding.dialer_type, binding.dialer_id) }}</p><p class="muted">{{ t('chainDesk.order') }} {{ binding.sort_order }} · r{{ binding.revision }} · {{ binding.enabled ? t('chainDesk.enabled') : t('chainDesk.disabled') }}</p><p v-if="binding.note">{{ binding.note }}</p></div><UiButton :disabled="s.busy || s.accepted" @click="begin(binding)">{{ t('chainDesk.edit') }}</UiButton></article>
      </section>
      <section v-if="s.draft" class="chain-editor" aria-labelledby="chain-editor-title"><div class="chain-toolbar"><h2 id="chain-editor-title">{{ t(s.draft.id ? 'chainDesk.edit' : 'chainDesk.create') }} <span v-if="s.dirty" class="muted">· {{ t('chainDesk.draft') }}</span></h2><UiButton :disabled="s.busy || s.accepted" @click="close">{{ t('chainDesk.close') }}</UiButton></div>
        <fieldset :disabled="s.busy || s.accepted">
          <label class="chain-check"><input v-model="s.draft.enabled" type="checkbox">{{ t('chainDesk.enabled') }}</label>
          <label>{{ t('chainDesk.target') }}<select v-model="s.draft.target_type" @change="s.draft.target_id = ''"><option v-for="kind in (['subscription', 'node_group', 'node'] as const)" :key="kind" :value="kind">{{ t(`chainDesk.${kind}`) }}</option></select></label>
          <label>{{ t('chainDesk.candidates') }}<select v-model="s.draft.target_id"><option value="" disabled>{{ t('chainDesk.select') }}</option><option v-if="s.draft.target_id && !options(s.draft.target_type).some(x => x.id === s.draft!.target_id)" :value="s.draft.target_id">{{ refLabel(s.draft.target_type, s.draft.target_id) }}</option><option v-for="item in options(s.draft.target_type)" :key="item.id" :value="item.id">{{ item.name || item.id }}</option></select></label>
          <p class="muted">{{ t(`chainDesk.${reference(s.draft.target_type, s.draft.target_id, s.options, s.optionsVerified).state}`) }}</p>
          <label>{{ t('chainDesk.hop') }}<select v-model="s.draft.dialer_type" @change="s.draft.dialer_id = ''"><option value="node">{{ t('chainDesk.node') }}</option><option value="node_group">{{ t('chainDesk.node_group') }}</option></select></label>
          <label>{{ t('chainDesk.candidates') }}<select v-model="s.draft.dialer_id"><option value="" disabled>{{ t('chainDesk.select') }}</option><option v-if="s.draft.dialer_id && !options(s.draft.dialer_type).some(x => x.id === s.draft!.dialer_id)" :value="s.draft.dialer_id">{{ refLabel(s.draft.dialer_type, s.draft.dialer_id) }}</option><option v-for="item in options(s.draft.dialer_type)" :key="item.id" :value="item.id">{{ item.name || item.id }}</option></select></label>
          <p class="muted">{{ t(`chainDesk.${reference(s.draft.dialer_type, s.draft.dialer_id, s.options, s.optionsVerified).state}`) }}</p>
          <label>{{ t('chainDesk.order') }}<input v-model.number="s.draft.sort_order" type="number" step="1"></label><label>{{ t('chainDesk.note') }}<textarea v-model="s.draft.note" rows="3" /></label>
        </fieldset>
        <div class="chain-toolbar"><UiButton :disabled="s.busy || s.accepted || s.conflict" @click="s.previewDraft">{{ t('chainDesk.preview') }}</UiButton><UiButton v-if="!s.accepted" variant="primary" :disabled="s.busy || s.conflict" @click="s.save()">{{ t('chainDesk.save') }}</UiButton><UiButton v-else variant="primary" :disabled="s.busy" @click="s.confirmSave">{{ t('chainDesk.confirm') }}</UiButton><UiButton v-if="s.draft.id" :disabled="s.busy || s.accepted || s.conflict" @click="deleteOpen = true">{{ t('chainDesk.remove') }}</UiButton><UiButton :disabled="s.busy" @click="s.compareServer">{{ t('chainDesk.compare') }}</UiButton></div>
        <section v-if="s.compareCopy" class="chain-compare"><h3>{{ t('chainDesk.serverCopy') }}</h3><p>{{ t('chainDesk.rebaseWarning') }}</p><dl v-if="serverBinding"><div v-for="key in (['target_type', 'target_id', 'dialer_type', 'dialer_id', 'enabled', 'sort_order', 'note', 'revision'] as const)" :key="key"><dt>{{ key }}</dt><dd>{{ serverBinding[key] }}</dd></div></dl><p v-else>{{ t('chainDesk.errors.removed') }}</p><div class="chain-toolbar"><template v-if="!s.accepted"><UiButton :disabled="s.busy" @click="s.rebase('local')">{{ t('chainDesk.local') }}</UiButton><UiButton :disabled="s.busy" @click="s.rebase('server')">{{ t('chainDesk.server') }}</UiButton></template><UiButton v-else :disabled="s.busy" @click="s.adoptServer">{{ t('chainDesk.reconcile') }}</UiButton></div></section>
        <EffectsLedger v-if="s.preview" :value="s.preview" draft :stale="s.previewStale" />
      </section>
    </div>
    <EffectsLedger v-if="s.effects" :value="s.effects" :stale="s.effectsStale" />
    <UiConfirm v-model:open="deleteOpen" :title="t('chainDesk.remove')" :description="t('chainDesk.removeConfirm')" :busy="s.busy" :confirm-label="t('chainDesk.remove')" @confirm="remove" />
  </WorkspacePage>
</template>
<style scoped>
.chain-toolbar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; } .chain-status { min-height: 28px; } .chain-workspace { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 24px; align-items: start; } .chain-list, .chain-editor { display: grid; gap: 16px; min-width: 0; } .chain-editor { padding: 20px; background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius-surface); } .binding-row { display: flex; align-items: start; justify-content: space-between; gap: 12px; border-bottom: 1px solid var(--line); padding: 16px 0; } .binding-row div { min-width: 0; } fieldset { border: 0; padding: 0; margin: 0; display: grid; gap: 12px; min-width: 0; } label { display: grid; gap: 8px; } .chain-check { display: flex; align-items: center; gap: 10px; } .chain-check input { width: 20px; min-height: 20px; } textarea { width: 100%; min-width: 0; resize: vertical; background: var(--surface); color: var(--ink); padding: 10px; border: 1px solid var(--control-line); border-radius: var(--radius-control); font: inherit; } .chain-compare { display: grid; gap: 12px; border-top: 1px solid var(--line); padding-top: 16px; } h3 { font-size: 15px; margin: 0; } dl div { display: grid; grid-template-columns: 130px minmax(0, 1fr); gap: 8px; } dd { overflow-wrap: anywhere; } @media(max-width: 1100px) { .chain-workspace { grid-template-columns: 1fr; } } @media(max-width: 767px) { .chain-editor { padding: 16px; } textarea { font-size: 16px; } }
</style>
