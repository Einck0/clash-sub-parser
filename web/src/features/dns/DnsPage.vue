<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import { useServices } from '../../shared/services'
import { useConfigurationGuard } from '../settings/useConfigurationGuard'
import { createDnsEditor } from './editor'
import { stringify, type Cell } from './document'
import { DNS_LIST_KEYS, DNS_MAPPING_KEYS, DNS_BOOLEAN_KEYS, DNS_BASIC_SCALAR_KEYS } from './dnsTypes'
import ProbeEvidence from './ProbeEvidence.vue'
const { t } = useI18n(), { api, session } = useServices()
const model = createDnsEditor(api), s = reactive(model)
useConfigurationGuard(model.dirty, () => t('dnsDesk.leave'))
const unregister = session.registerCleanup(model.clear)
onBeforeUnmount(() => { unregister(); model.clear() })
onMounted(() => { if (session.canRead.value) void model.load() })
function reload() { if (!s.dirty || window.confirm(t('dnsDesk.discard'))) void model.load() }
function mappingText(key: string) { return s.mappingText(key) }
function cell(value: Cell) { return value.present && value.value ? stringify(value.value) : t('dnsDesk.unsetValue') }
function booleanInput(key: string, event: Event) { const value = (event.target as HTMLSelectElement).value; if (!value) s.unset(key); else s.setField(key, value === 'true') }
</script>
<template>
  <WorkspacePage :description="t('dnsDesk.intro')">
    <div class="dns-toolbar"><p>{{ s.dirty ? t('dnsDesk.draft') : s.saved ? t('dnsDesk.saved') : t('dnsDesk.unknown') }}<span v-if="s.saved"> · r{{ s.saved.revision }}</span></p><UiButton :disabled="s.busy" @click="reload">{{ t('dnsDesk.reload') }}</UiButton></div>
    <div class="dns-feedback" aria-live="polite"><p v-if="s.busy">{{ t('dnsDesk.busy') }}</p><p v-if="s.error" role="alert" class="field-error">{{ t(`dnsDesk.errors.${s.error}`) }}</p><p v-if="s.notice">{{ t(`dnsDesk.notices.${s.notice}`) }}</p></div>
    <template v-if="s.saved">
      <fieldset class="dns-editor" :disabled="s.busy || s.accepted">
        <label class="dns-check"><input v-model="s.enabled" type="checkbox" @change="s.edited">{{ t('dnsDesk.enabled') }}</label>
        <div class="dns-modes" :aria-label="t('dnsDesk.visual')"><UiButton :aria-pressed="s.mode === 'visual'" @click="s.switchMode('visual')">{{ t('dnsDesk.visual') }}</UiButton><UiButton :aria-pressed="s.mode === 'raw'" @click="s.switchMode('raw')">{{ t('dnsDesk.yaml') }}</UiButton></div>
        <label v-show="s.mode === 'raw'" class="dns-field">{{ t('dnsDesk.yaml') }}<textarea v-model="s.raw" rows="24" spellcheck="false" @input="s.edited" /></label>
        <div v-show="s.mode === 'visual'" class="dns-visual">
          <section><h2>{{ t('dnsDesk.resolvers') }}</h2><div class="dns-grid">
            <section v-for="key in DNS_LIST_KEYS" :key="key" class="dns-card"><div class="dns-card-heading"><h3><code>{{ key }}</code></h3><UiButton @click="s.unset(key)">{{ t('dnsDesk.unset') }}</UiButton></div>
              <p v-if="!Object.hasOwn(s.draft, key)" class="muted">{{ t('dnsDesk.unsetValue') }}</p>
              <ol><li v-for="(item, index) in s.list(key)" :key="index"><input :aria-label="`${key} ${index + 1}`" :value="item" @input="s.setField(key, s.list(key).map((v, i) => i === index ? ($event.target as HTMLInputElement).value : v))"><div class="dns-row-actions"><UiButton :aria-label="`${t('dnsDesk.up')} ${key} ${index + 1}`" :disabled="index === 0" @click="s.moveList(key, index, -1)">↑</UiButton><UiButton :aria-label="`${t('dnsDesk.down')} ${key} ${index + 1}`" :disabled="index === s.list(key).length - 1" @click="s.moveList(key, index, 1)">↓</UiButton><UiButton :aria-label="`${t('dnsDesk.remove')} ${key} ${index + 1}`" @click="s.setField(key, s.list(key).filter((_, i) => i !== index))">{{ t('dnsDesk.remove') }}</UiButton></div></li></ol>
              <label class="dns-field">{{ t('dnsDesk.paste') }}<textarea v-model="s.listInputs[key]" rows="2" spellcheck="false" /></label><UiButton @click="s.addList(key)">{{ t('dnsDesk.add') }}</UiButton>
            </section>
          </div></section>
          <section><h2>{{ t('dnsDesk.behavior') }}</h2><div class="dns-grid dns-card">
            <div v-for="key in DNS_BASIC_SCALAR_KEYS" :key="key" class="dns-field"><label :for="`dns-${key}`"><code>{{ key }}</code></label><input :id="`dns-${key}`" :value="s.draft[key] ?? ''" @input="s.setField(key, ($event.target as HTMLInputElement).value)"><UiButton @click="s.unset(key)">{{ t('dnsDesk.unset') }}</UiButton></div>
            <label v-for="key in DNS_BOOLEAN_KEYS" :key="key" class="dns-field"><code>{{ key }}</code><select :value="s.draft[key] === undefined ? '' : String(s.draft[key])" @change="booleanInput(key, $event)"><option value="">{{ t('dnsDesk.unsetValue') }}</option><option value="true">{{ t('dnsDesk.yes') }}</option><option value="false">{{ t('dnsDesk.no') }}</option></select></label>
          </div></section>
          <section><h2>{{ t('dnsDesk.mappings') }}</h2><p class="muted">{{ t('dnsDesk.mappingHint') }}</p><div class="dns-grid"><div v-for="key in DNS_MAPPING_KEYS" :key="key" class="dns-card"><label class="dns-field"><code>{{ key }}</code><textarea :value="mappingText(key)" rows="6" spellcheck="false" :aria-invalid="s.invalidMaps.includes(key)" @input="s.setMapping(key, ($event.target as HTMLTextAreaElement).value)" /></label><p v-if="s.invalidMaps.includes(key)" role="alert" class="field-error">{{ t('dnsDesk.errors.invalidYaml') }}</p><UiButton @click="s.unset(key)">{{ t('dnsDesk.unset') }}</UiButton></div></div></section>
        </div>
      </fieldset>
      <div class="dns-actions"><UiButton :disabled="s.busy || s.accepted" @click="s.validateDraft">{{ t('dnsDesk.validate') }}</UiButton><UiButton v-if="!s.accepted" variant="primary" :disabled="s.busy || s.conflict" @click="s.save">{{ t('dnsDesk.save') }}</UiButton><UiButton v-else variant="primary" :disabled="s.busy" @click="s.confirmSave">{{ t('dnsDesk.confirm') }}</UiButton><UiButton :disabled="s.busy || s.accepted" @click="s.compareServer">{{ t('dnsDesk.compare') }}</UiButton></div>
      <section v-if="s.server" class="dns-conflicts"><h2>{{ t('dnsDesk.compare') }} · r{{ s.server.revision }}</h2><article v-for="change in s.changes" :key="change.id" class="dns-card"><h3><code>{{ change.key ?? t('dnsDesk.rootOrder') }}</code></h3><div class="dns-comparison"><div v-for="side in (['base', 'local', 'server'] as const)" :key="side"><h4>{{ t(`dnsDesk.${side}`) }}</h4><pre>{{ cell(change[side]) }}</pre></div></div><label v-if="change.kind === 'conflict'" class="dns-field">{{ t('dnsDesk.change') }}<select v-model="s.choices[change.id]" :disabled="s.busy || s.accepted"><option :value="undefined" disabled>{{ t('dnsDesk.unknown') }}</option><option value="local">{{ t('dnsDesk.local') }}</option><option value="server">{{ t('dnsDesk.server') }}</option></select></label></article><div class="dns-actions"><UiButton v-if="s.accepted" :disabled="s.busy" @click="s.adoptServer">{{ t('dnsDesk.adopt') }}</UiButton><UiButton v-else :disabled="s.busy || s.unresolved" @click="s.rebase">{{ t('dnsDesk.rebase') }}</UiButton><UiButton :disabled="s.busy" @click="s.server = null">{{ t('dnsDesk.cancelCompare') }}</UiButton></div></section>
      <section v-if="s.preview" class="dns-card"><h2>{{ t('dnsDesk.preview') }}</h2><p v-if="s.previewStale" class="text-caution">{{ t('dnsDesk.stale') }}</p><pre>{{ s.preview.raw_yaml }}</pre><ProbeEvidence :value="s.preview.probe" draft /></section>
      <ProbeEvidence :value="s.saved.probe" :revision="s.saved.revision" />
    </template>
  </WorkspacePage>
</template>
<style scoped>
.dns-toolbar, .dns-actions, .dns-modes, .dns-card-heading, .dns-row-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; } .dns-toolbar, .dns-card-heading { justify-content: space-between; } .dns-feedback { min-height: 28px; } .dns-editor { border: 0; padding: 0; margin: 0; min-width: 0; display: grid; gap: 20px; } .dns-check { display: flex; gap: 10px; align-items: center; } .dns-check input { width: 20px; min-height: 20px; } .dns-visual, .dns-visual section, .dns-conflicts { display: grid; gap: 16px; min-width: 0; } .dns-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr)); gap: 16px; } .dns-card { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius-surface); padding: 16px; min-width: 0; display: grid; gap: 12px; } h3, h4 { font-size: 14px; margin: 0; } code { overflow-wrap: anywhere; } .dns-field { display: grid; gap: 8px; min-width: 0; } textarea { width: 100%; min-width: 0; resize: vertical; background: var(--surface); color: var(--ink); border: 1px solid var(--control-line); border-radius: var(--radius-control); padding: 10px; font: 14px/1.6 var(--font-code); } ol { list-style: none; padding: 0; margin: 0; display: grid; gap: 8px; } li { display: grid; gap: 6px; } .dns-actions { padding-block: 12px; } .dns-comparison { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; } pre { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; font: 13px/1.6 var(--font-code); max-height: 480px; overflow: auto; } [aria-pressed='true'] { border-color: var(--accent); color: var(--accent); } @media(max-width: 767px) { .dns-comparison { grid-template-columns: 1fr; } textarea { font-size: 16px; } }
</style>
