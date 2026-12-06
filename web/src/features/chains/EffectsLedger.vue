<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Effects } from './desk'
defineProps<{ value: Effects; draft?: boolean; stale?: boolean }>()
const { t, te } = useI18n()
</script>
<template>
  <section class="effect-ledger"><h2>{{ t(draft ? 'chainDesk.draftEffects' : 'chainDesk.savedEffects') }}</h2><p v-if="stale" class="text-caution">{{ t('chainDesk.stale') }}</p><p v-if="!value.effects.length" class="muted">{{ t('chainDesk.noEffects') }}</p>
    <article v-for="effect in value.effects" :key="effect.binding_id"><code class="muted">{{ effect.binding_id }}</code><dl><div v-for="metric in (['target', 'chain', 'skip'] as const)" :key="metric"><dt>{{ t(`chainDesk.${metric}Count`) }}</dt><dd>{{ effect[`${metric}_count`] }}</dd></div><div><dt>{{ t('chainDesk.overrideCount') }}</dt><dd>{{ effect.overridden_count }}</dd></div></dl>
      <details v-if="effect.chain_samples?.length || effect.skip_samples?.length || effect.diagnostics?.length"><summary>{{ t('chainDesk.samples') }} / {{ t('chainDesk.reasons') }}</summary><h3>{{ t('chainDesk.samples') }}</h3><ul><li v-for="sample in effect.chain_samples" :key="sample">{{ sample }}</li></ul><h3>{{ t('chainDesk.skips') }}</h3><ul><li v-for="sample in effect.skip_samples" :key="sample">{{ sample }}</li></ul><ul><li v-for="(diagnostic, i) in effect.diagnostics" :key="i"><code>{{ diagnostic.code }}</code> — {{ t(te(`chainDesk.reasonCodes.${diagnostic.code}`) ? `chainDesk.reasonCodes.${diagnostic.code}` : 'chainDesk.reasonCodes.unknown') }}<span v-if="diagnostic.excluded_count !== undefined"> · {{ diagnostic.excluded_count }}</span></li></ul></details>
    </article>
    <details v-if="value.nodes.length"><summary>{{ t('chainDesk.assignments') }}</summary><ul><li v-for="node in value.nodes" :key="node.logical_id">{{ node.display_name || node.logical_id }} → {{ node.dialer_proxy || '—' }} <span class="muted">{{ node.chain_source }}</span></li></ul></details>
  </section>
</template>
<style scoped>
.effect-ledger { display: grid; gap: 16px; min-width: 0; } article { padding: 16px; background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius-surface); display: grid; gap: 12px; } dl { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; } dt { color: var(--ink-muted); } dd { font-weight: 650; font-variant-numeric: tabular-nums; } li, code { overflow-wrap: anywhere; } h3 { font-size: 13px; } summary { cursor: pointer; min-height: 40px; } @media(max-width: 420px) { dl { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
