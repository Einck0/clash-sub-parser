<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ProbeDNSStatus } from './dnsTypes'
import { applied, diagnosticKey } from './probeEvidence'
defineProps<{ value: ProbeDNSStatus; draft?: boolean; revision?: number }>()
const { t } = useI18n()
</script>
<template>
  <section class="dns-evidence">
    <h3>{{ t(draft ? 'dnsDesk.draftProbe' : 'dnsDesk.runtime') }}</h3>
    <p class="evidence-state">{{ t(`dnsDesk.states.${value.state}`) }}</p><p v-if="!draft">{{ t(applied(value, revision) ? 'dnsDesk.applied' : 'dnsDesk.notApplied') }}</p>
    <dl><div><dt>{{ t('dnsDesk.source') }}</dt><dd>{{ t(`dnsDesk.sources.${value.source}`) }}</dd></div><div><dt>{{ t('dnsDesk.revision') }}</dt><dd>{{ value.settings_revision }}</dd></div><div><dt>{{ t('dnsDesk.generation') }}</dt><dd>{{ value.generation ?? t('dnsDesk.unknown') }}</dd></div></dl>
    <p>{{ t('dnsDesk.nodeSource') }}: {{ value.node_source }} · {{ t('dnsDesk.bootstrap') }}: {{ value.bootstrap_source }}</p>
    <p>{{ t('dnsDesk.active') }}: {{ value.active_fields.join(', ') || t('dnsDesk.none') }}</p>
    <p>{{ t('dnsDesk.exportOnly') }}: {{ value.export_only_fields.join(', ') || t('dnsDesk.none') }}</p>
    <ul v-if="value.diagnostics.length" :aria-label="t('dnsDesk.diagnostics')"><li v-for="(item, i) in value.diagnostics" :key="i"><code>{{ item.code }}</code> · {{ item.field }} — {{ t(`dnsDesk.diagnosticCodes.${diagnosticKey(item.code)}`) }}</li></ul>
  </section>
</template>
<style scoped>
.dns-evidence { display: grid; gap: 10px; padding: 16px; border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); min-width: 0; }
h3 { font-size: 14px; margin: 0; } dl { display: grid; gap: 8px; } dl div { display: grid; grid-template-columns: 110px minmax(0, 1fr); gap: 8px; } dt { color: var(--ink-muted); } dd, code { overflow-wrap: anywhere; } .evidence-state { font-weight: 650; } ul { margin: 0; padding-inline-start: 20px; }
</style>
