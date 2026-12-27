<script setup lang="ts">
import { t } from '@/locale'
import { label, type Check } from './tasks'
defineProps<{platforms:Record<string,Check>}>()
</script>
<template>
  <div v-for="(platform,name) in platforms" :key="name" class="section">
    <div class="row"><strong>{{ name }}</strong><span>{{ label(platform.verdict) }}</span>
      <span>{{ platform.region }} {{ platform.sub_tier }}</span>
      <span v-if="platform.exit_region">{{ t('出口','Exit') }} {{ platform.exit_region }}</span>
      <span v-if="platform.latency_ms">{{ platform.latency_ms }} ms</span>
    </div>
    <p v-if="platform.reason || platform.failure_stage || platform.summary">{{ platform.failure_stage }} {{ platform.reason }} {{ platform.summary }}</p>
    <div v-for="(check,key) in platform.checks" :key="key" class="row muted">
      <span>{{ key }} · {{ label(check.verdict) }}</span><span>{{ check.evidence_scope }}</span>
      <span v-if="check.status_code">HTTP {{ check.status_code }}</span><span>{{ check.reason }}</span>
    </div>
  </div>
</template>
<style scoped>.section { overflow-wrap:anywhere }</style>
