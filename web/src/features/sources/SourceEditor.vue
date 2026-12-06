<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import { createConfirmation } from '../probes/confirmation'
import { editSource, emptySource, sourcePayload, sourceRecord, suggestedName, type Source } from './model'
const props = defineProps<{ source: Source | null }>()
const emit = defineEmits<{ saved: [source: Source]; dirty: [dirty: boolean] }>()
const { t } = useI18n(); const { api, session } = useServices()
const draft = reactive(props.source ? editSource(props.source) : emptySource())
const initial = ref(JSON.stringify(draft))
const dirty = computed(() => JSON.stringify(draft) !== initial.value)
let active = true
const nameEdited = ref(!!props.source)
const write = createConfirmation<string>(); const { state } = write
const revision = ref(props.source?.revision)
const identity = ref(props.source?.id)
const targets = computed({ get: () => draft.config.target_groups.join('\n'), set: value => { draft.config.target_groups = value.split('\n').map(v => v.trim()).filter(Boolean) } })
const writable = computed(() => ['idle', 'rejected'].includes(state.value) && session.canRead.value)
function changeURL(event: Event) { draft.source_url_secret_ref = (event.target as HTMLInputElement).value; if (!nameEdited.value) draft.name = suggestedName(draft.source_url_secret_ref) }
const ruleIDs = new WeakMap<object,string>()
function ruleID(rule: object) { let id = ruleIDs.get(rule); if (!id) { id = crypto.randomUUID(); ruleIDs.set(rule,id) } return id }
function move<T>(items: T[], index: number, delta: number) { const next = index + delta; if (next < 0 || next >= items.length) return; const [item] = items.splice(index, 1); if (item !== undefined) items.splice(next, 0, item) }
async function confirm(id: string) {
  const source = sourceRecord(await api.get(`/api/v1/subscriptions/${encodeURIComponent(id)}`))
  if (!active || source.id !== id) throw new Error('identity')
  identity.value = id; revision.value = source.revision; initial.value = JSON.stringify(draft); emit('saved', source)
}
async function save() {
  if (!writable.value) return
  await write.submit(async () => {
    const result = sourceRecord(identity.value ? await api.patch(`/api/v1/subscriptions/${encodeURIComponent(identity.value)}`, sourcePayload(draft, true), { headers: { 'If-Match': revision.value! } }) : await api.post('/api/v1/subscriptions', sourcePayload(draft, false)))
    if (!active) throw new Error('disposed')
    identity.value = result.id
    return result.id
  }, confirm)
}
async function reload() {
  if (state.value === 'accepted') { await write.reconcile(confirm); return }
  if (!identity.value || !window.confirm(t('sourceEditor.discard'))) return
  try { const source = sourceRecord(await api.get(`/api/v1/subscriptions/${encodeURIComponent(identity.value)}`)); if (!active) return; Object.assign(draft, editSource(source)); initial.value = JSON.stringify(draft); revision.value = source.revision; write.reset() } catch { /* Keep the conflict and draft until a canonical read is available. */ }
}
const unregister = session.registerCleanup(() => { active = false; write.reset(); Object.assign(draft, emptySource()) })
onScopeDispose(() => { active = false; unregister(); write.reset(); Object.assign(draft, emptySource()) })
// The parent owns close protection; no background read ever resets this form.
watch(dirty, value => emit('dirty', value), { immediate: true })
</script>
<template>
  <form class="source-editor" @submit.prevent="save">
    <fieldset :disabled="!writable" class="editor-fields">
      <div class="editor-grid">
        <label>{{ t('sourceEditor.name') }}<input v-model="draft.name" required maxlength="200" @input="nameEdited = true" /></label>
        <label>{{ t('sourceEditor.url') }}<input :value="draft.source_url_secret_ref" :required="!source" type="url" autocomplete="off" spellcheck="false" @input="changeURL" /><small>{{ t('sourceEditor.urlHint') }}</small></label>
        <label>{{ t('sourceEditor.prefix') }}<input v-model="draft.prefix" /></label>
        <label class="check-field"><input v-model="draft.enabled" type="checkbox" />{{ t('sourceEditor.enabled') }}</label>
      </div>
      <h3>{{ t('sourceEditor.refreshPolicy') }}</h3>
      <div class="editor-grid">
        <label>{{ t('sourceEditor.interval') }}<input v-model.number="draft.refresh_policy.interval_seconds" type="number" min="1" required /></label>
        <label>{{ t('sourceEditor.timeout') }}<input v-model.number="draft.refresh_policy.timeout_seconds" type="number" min="1" required /></label>
        <label class="wide-field">{{ t('sourceEditor.cron') }}<input v-model="draft.config.cron_schedule" /><small>{{ t('sourceEditor.cronHint') }}</small></label>
        <label>{{ t('sourceEditor.probePolicy') }}<select v-model="draft.config.probe_policy.mode"><option value="inherit">{{ t('sourceEditor.inherit') }}</option><option value="disabled">{{ t('sourceEditor.disabled') }}</option><option value="custom">{{ t('sourceEditor.custom') }}</option></select></label>
        <label v-if="draft.config.probe_policy.mode === 'custom'">{{ t('sourceEditor.probeInterval') }}<input v-model.number="draft.config.probe_policy.interval_seconds" type="number" min="60" max="604800" required /></label>
      </div>
      <details><summary>{{ t('sourceEditor.advanced') }}</summary><div class="editor-grid">
        <label>{{ t('sourceEditor.ua') }}<input v-model="draft.refresh_policy.user_agent_policy" required /></label>
        <label>{{ t('sourceEditor.proxy') }}<input v-model="draft.refresh_policy.fetch_proxy_ref" /></label>
        <label>{{ t('sourceEditor.maxBytes') }}<input v-model.number="draft.refresh_policy.max_response_bytes" type="number" min="1" required /></label>
        <label class="check-field"><input v-model="draft.config.auto_test" type="checkbox" />{{ t('sourceEditor.autoTest') }}</label>
      </div></details>
      <section><div class="editor-heading"><h3>{{ t('sourceEditor.rename') }}</h3><UiButton @click="draft.config.rename_rules.push({ pattern: '', replace: '' })">{{ t('sourceEditor.addRule') }}</UiButton></div>
        <div v-for="(rule, index) in draft.config.rename_rules" :key="ruleID(rule)" class="rule-row"><label>{{ t('sourceEditor.pattern') }}<input v-model="rule.pattern" required /></label><label>{{ t('sourceEditor.replacement') }}<input v-model="rule.replace" /></label><div class="row-actions"><UiButton :disabled="index === 0" @click="move(draft.config.rename_rules, index, -1)">{{ t('sourceEditor.up') }}</UiButton><UiButton :disabled="index === draft.config.rename_rules.length - 1" @click="move(draft.config.rename_rules, index, 1)">{{ t('sourceEditor.down') }}</UiButton><UiButton @click="draft.config.rename_rules.splice(index, 1)">{{ t('sourceEditor.remove') }}</UiButton></div></div>
      </section>
      <section><div class="editor-heading"><h3>{{ t('sourceEditor.filters') }}</h3><UiButton @click="draft.config.filter_rules.push({ type: 'exclude', pattern: '' })">{{ t('sourceEditor.addRule') }}</UiButton></div>
        <div v-for="(rule, index) in draft.config.filter_rules" :key="ruleID(rule)" class="rule-row"><label>{{ t('sourceEditor.filters') }}<select v-model="rule.type"><option value="include">{{ t('sourceEditor.include') }}</option><option value="exclude">{{ t('sourceEditor.exclude') }}</option></select></label><label>{{ t('sourceEditor.pattern') }}<input v-model="rule.pattern" required /></label><div class="row-actions"><UiButton :disabled="index === 0" @click="move(draft.config.filter_rules, index, -1)">{{ t('sourceEditor.up') }}</UiButton><UiButton :disabled="index === draft.config.filter_rules.length - 1" @click="move(draft.config.filter_rules, index, 1)">{{ t('sourceEditor.down') }}</UiButton><UiButton @click="draft.config.filter_rules.splice(index, 1)">{{ t('sourceEditor.remove') }}</UiButton></div></div>
      </section>
      <label>{{ t('sourceEditor.targets') }}<textarea v-model="targets" rows="3" /><small>{{ t('sourceEditor.targetHint') }}</small></label>
    </fieldset>
    <footer class="editor-footer"><p v-if="state !== 'idle'" role="status">{{ t(`sourceEditor.${state}`) }}</p><UiButton v-if="state === 'accepted' || state === 'conflict' || state === 'uncertain' && !!identity" @click="reload">{{ t('sourceEditor.reload') }}</UiButton><UiButton type="submit" variant="primary" :disabled="!writable" :busy="state === 'submitting'">{{ t('sourceEditor.save') }}</UiButton></footer>
  </form>
</template>
<style scoped>
.source-editor { display: grid; gap: 24px; margin-top: 24px; }
.editor-fields { border: 0; padding: 0; margin: 0; display: grid; gap: 24px; min-width: 0; }
.editor-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
label { display: grid; gap: 6px; min-width: 0; }
small { color: var(--ink-muted); }
.check-field { display: flex; align-items: center; gap: 10px; }
.check-field input { width: 20px; min-height: 20px; }
.wide-field { grid-column: 1 / -1; }
.editor-heading, .editor-footer, .row-actions { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.editor-heading { justify-content: space-between; margin-bottom: 12px; }
.rule-row { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; padding-block: 12px; border-bottom: 1px solid var(--line); }
.row-actions { grid-column: 1 / -1; }
textarea { width: 100%; font: inherit; color: var(--ink); background: var(--surface); border: 1px solid var(--control-line); border-radius: var(--radius-control); padding: 10px; resize: vertical; }
summary { cursor: pointer; margin-bottom: 12px; }
.editor-footer { position: sticky; bottom: -24px; background: var(--surface); padding-block: 16px; border-top: 1px solid var(--line); justify-content: flex-end; }
.editor-footer p { flex: 1 1 200px; }
:global(.dialog-panel:has(.source-editor)) { width: min(820px, calc(100% - 32px)); }
@media(max-width: 600px) { .editor-grid, .rule-row { grid-template-columns: 1fr; } :global(.dialog-panel:has(.source-editor)) { inset: 0; transform: none; width: 100%; height: 100dvh; max-height: 100dvh; border-radius: 0; } .editor-footer { bottom: -16px; } }
</style>
