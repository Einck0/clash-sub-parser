<script setup lang="ts">
import { t } from '@/locale'
import { type Observation, date, label } from './tasks'
import PlatformChecks from './PlatformChecks.vue'
defineProps<{entry:Observation}>()
</script>
<template>
  <details class="entry">
    <summary>{{ date(entry.observed_at) }} · {{ label(entry.kind) }} · {{ label(entry.verdict) }}</summary>
    <div class="stack">
      <div class="row"><RouterLink :to="{name:'nodes-detail',params:{id:entry.node_logical_id}}">{{ entry.node_logical_id }}</RouterLink>
        <span>{{ t('连接版本','Revision') }} {{ entry.connection_revision ?? '—' }}</span>
        <RouterLink :to="{name:'probes-detail',params:{id:entry.probe_run_id}}">{{ t('任务','Task') }} {{ entry.probe_run_id }}</RouterLink>
      </div>
      <div class="row">
        <span v-if="entry.latency_ms > 0">{{ entry.latency_ms }} ms</span>
        <span v-if="entry.throughput != null">{{ entry.throughput }} KiB/s</span>
        <span v-if="entry.risk_score">{{ t('风险分','Risk score') }} {{ entry.risk_score }}</span>
        <span v-if="entry.network_class">{{ label(entry.network_class) }}</span>
        <span v-if="entry.risk_source">{{ entry.risk_source.provider }} / {{ entry.risk_source.schema_version }}</span>
        <span v-if="entry.region">{{ entry.region }}</span>
      </div>
      <p v-if="entry.redacted_summary">{{ entry.redacted_summary }}</p>
      <template v-if="entry.attempt">
        <p>{{ entry.attempt.executed ? t('已执行','Executed') : t('未执行','Not executed') }} · {{ entry.attempt.engine }} · {{ entry.attempt.category }} {{ entry.attempt.failure_stage }} {{ entry.attempt.reason }}</p>
        <p v-if="entry.attempt.dns">DNS · {{ entry.attempt.dns.state }} · {{ entry.attempt.dns.source }} · {{ t('版本','Revision') }} {{ entry.attempt.dns.settings_revision }} · {{ entry.attempt.dns.node_source }} / {{ entry.attempt.dns.bootstrap_source }}</p>
        <div v-if="entry.attempt.dns_query">DNS · {{ entry.attempt.dns_query.stage }} {{ entry.attempt.dns_query.code }}
          <p v-for="(query,i) in entry.attempt.dns_query.observed" :key="i">{{ query.stage }} · {{ query.method }} · {{ query.code }} × {{ query.count }}</p>
        </div>
      </template>
      <PlatformChecks v-if="entry.platforms" :platforms="entry.platforms" />
    </div>
  </details>
</template>
<style scoped>
.entry { overflow-wrap:anywhere; border-bottom:1px solid var(--line) }
summary { cursor:pointer; padding:14px 0 }
.stack { padding:12px; background:var(--surface) }
</style>
