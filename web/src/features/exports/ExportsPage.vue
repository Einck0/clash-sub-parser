<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
const { t } = useI18n()
const clients = ['Mihomo', 'sing-box', 'Surge', 'Quantumult X']
</script>
<template>
  <WorkspacePage :description="t('exports.intro')">
    <section class="client-section"><h2>{{ t('exports.clients') }}</h2><dl class="client-targets"><div v-for="client in clients" :key="client"><dt>{{ client }}</dt><dd>{{ t(client === 'Mihomo' ? 'exports.full' : 'exports.nodesOnly') }}<p v-if="client === 'Mihomo'" class="muted">{{ t('exports.mihomoAlias') }}</p></dd></div></dl></section>
    <PlannedSection :title="t('exports.live')" :description="t('exports.liveNote')" />
    <PlannedSection :title="t('exports.snapshot')" :description="t('exports.snapshotNote')" />
    <aside class="boundary-note"><strong>{{ t('exports.boundary') }}</strong><p>{{ t('exports.boundaryNote') }}</p></aside>
  </WorkspacePage>
</template>
