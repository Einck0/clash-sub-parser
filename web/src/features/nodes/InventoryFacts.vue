<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { kinds, speedFacts, type InventoryNode } from './inventoryModel'
const props = defineProps<{ node: InventoryNode; compact?: boolean }>(); const { t, te } = useI18n()
const speed = computed(() => speedFacts(props.node.capabilities.speed))
function label(value?: string) { return value && te(`nodeDesk.${value}`) ? t(`nodeDesk.${value}`) : value || '—' }
</script>
<template>
  <div v-if="compact" class="compact-facts"><p><strong>{{ speed.latest?.throughput ?? speed.previous?.throughput ?? '—' }}</strong> KiB/s</p><p class="muted">{{ node.capabilities.geo?.region || '—' }} · {{ t('nodeDesk.latency') }} {{ node.latency_ms ?? '—' }} ms</p><small v-if="speed.latest || speed.previous">{{ speed.current ? t('nodeDesk.current') : t('nodeDesk.historical') }}</small><small v-if="node.capabilities.speed && !speed.latest">{{ t('nodeDesk.latest') }}: {{ label(node.capabilities.speed.verdict) }}</small></div>
  <div v-else class="facts-grid">
    <section v-for="kind in kinds" :key="kind" class="fact-section"><h3>{{ t(`nodeDesk.${kind}`) }}</h3>
      <template v-if="node.capabilities[kind]">
        <div class="fact-head"><strong>{{ label(node.capabilities[kind]!.verdict) }}</strong><span v-if="node.capabilities[kind]!.stale">{{ t('nodeDesk.stale') }}</span></div>
        <p>{{ t('nodeDesk.observed') }}: <time>{{ node.capabilities[kind]!.observed_at || '—' }}</time></p>
        <p v-if="node.capabilities[kind]!.reason">{{ t('nodeDesk.reason') }}: {{ label(node.capabilities[kind]!.reason) }}</p>
        <p v-if="node.capabilities[kind]!.stale_reason" class="text-caution">{{ label(node.capabilities[kind]!.stale_reason) }}</p>
        <p v-if="node.capabilities[kind]!.region">{{ t('nodeDesk.region') }}: {{ node.capabilities[kind]!.region }}</p>
        <p v-if="kind === 'baseline'">{{ t('nodeDesk.latency') }}: {{ node.capabilities[kind]!.latency_ms ?? '—' }} ms</p>
        <template v-if="kind === 'speed'"><p>{{ t('nodeDesk.latest') }}: <strong>{{ speed.latest?.throughput ?? '—' }} KiB/s</strong> · {{ speed.current ? t('nodeDesk.current') : t('nodeDesk.historical') }}</p><div v-if="speed.previous" class="previous-speed"><p>{{ t('nodeDesk.lastSuccess') }}: <strong>{{ speed.previous.throughput }} KiB/s</strong></p><time>{{ speed.previous.observed_at }}</time><p>{{ label(speed.previous.stale_reason) }}</p></div></template>
        <template v-if="kind === 'ip_risk'"><p>{{ t('nodeDesk.risk') }}: {{ node.capabilities[kind]!.risk_score ?? '—' }} · {{ node.capabilities[kind]!.network_class || '—' }}</p><p>{{ node.capabilities[kind]!.anonymizer_traits?.join(' · ') || '—' }}</p><p>{{ node.capabilities[kind]!.risk_source?.name || '—' }}</p></template>
        <dl v-if="node.capabilities[kind]!.platforms" class="platforms"><div v-for="(platform, name) in node.capabilities[kind]!.platforms" :key="name"><dt>{{ name }}</dt><dd>{{ label(platform.verdict) }} · {{ platform.region || '—' }}<span v-if="platform.sub_tier"> · {{ platform.sub_tier }}</span><p v-if="platform.reason">{{ label(platform.reason) }}</p><time v-if="platform.observed_at">{{ platform.observed_at }}</time></dd></div></dl>
      </template><p v-else class="muted">{{ t('nodeDesk.notMeasured') }}</p>
    </section>
  </div>
</template>
<style scoped>
.compact-facts { font-variant-numeric: tabular-nums; font-size: 12px; }
.compact-facts strong { font-size: 14px; }
small { display: block; color: var(--ink-muted); }
.facts-grid { display: grid; grid-template-columns: repeat(2,minmax(0,1fr)); gap: 24px; }
.fact-section { border-top: 1px solid var(--line); padding-top: 16px; overflow-wrap: anywhere; }
h3 { margin: 0 0 10px; font-size: 15px; }
.fact-head { display: flex; justify-content: space-between; gap: 8px; }
time { font-size: 12px; color: var(--ink-muted); }
.previous-speed { margin-top: 12px; padding: 12px; background: var(--surface-muted); }
.platforms { margin-top: 12px; }
.platforms > div { display: grid; grid-template-columns: 100px 1fr; gap: 10px; padding-block: 7px; border-top: 1px solid var(--line); }
@media(max-width: 600px) { .facts-grid { grid-template-columns: 1fr; } }
</style>
