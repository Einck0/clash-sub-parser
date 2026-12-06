<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
const { t } = useI18n()
const kinds = ['baseline', 'geo', 'streaming', 'ai', 'speed', 'ip_risk'] as const
</script>
<template>
  <PlannedSection :title="t('nodes.evidence')" :description="t('nodes.evidenceNote')"><ul class="capability-list"><li v-for="kind in kinds" :key="kind">{{ t(`nodes.kinds.${kind}`) }}</li></ul></PlannedSection>
</template>
