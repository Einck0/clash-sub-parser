<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import ProbeCapabilities from '../probes/ProbeCapabilities.vue'
import { useNodeSummary } from './queries'
const { t } = useI18n()
const { data, isPending, isFetching, error, refetch } = useNodeSummary()
</script>
<template>
  <WorkspacePage :description="t('nodes.intro')">
    <section class="summary-strip"><div class="section-heading"><h2>{{ t('nodes.summary') }}</h2><UiButton :busy="isFetching" @click="refetch()">{{ t('common.refresh') }}</UiButton></div>
      <QueryState :pending="isPending" :fetching="isFetching" :error="error" :has-data="!!data" @retry="refetch()"><p class="summary-value">{{ data?.total }} <span>{{ t('nav.nodes') }} · {{ t('common.readOnly') }}</span></p></QueryState>
    </section>
    <PlannedSection :title="t('nodes.inventory')" :description="t('nodes.inventoryNote')"><ul class="column-outline node-columns" aria-hidden="true"><li v-for="column in ['name', 'health', 'egress', 'capability', 'speed']" :key="column">{{ t(`nodes.columns.${column}`) }}</li></ul></PlannedSection>
    <div class="workspace-split"><PlannedSection :title="t('nodes.detail')" :description="t('nodes.detailNote')" /><ProbeCapabilities /></div>
  </WorkspacePage>
</template>
