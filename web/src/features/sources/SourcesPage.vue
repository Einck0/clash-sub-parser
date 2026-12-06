<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import { useSourceSummary } from './queries'
const { t } = useI18n()
const { data, isPending, isFetching, error, refetch } = useSourceSummary()
</script>
<template>
  <WorkspacePage :description="t('sources.intro')">
    <section class="summary-strip"><div class="section-heading"><h2>{{ t('sources.summary') }}</h2><UiButton :busy="isFetching" @click="refetch()">{{ t('common.refresh') }}</UiButton></div>
      <QueryState :pending="isPending" :fetching="isFetching" :error="error" :has-data="!!data" @retry="refetch()"><p class="summary-value">{{ data?.total }} <span>{{ t('nav.sources') }} · {{ t('common.readOnly') }}</span></p></QueryState>
    </section>
    <PlannedSection :title="t('sources.inventory')" :description="t('sources.inventoryNote')"><ul class="column-outline source-columns" aria-hidden="true"><li v-for="column in ['name', 'status', 'usage', 'refresh']" :key="column">{{ t(`sources.columns.${column}`) }}</li></ul></PlannedSection>
    <dl class="definition-list"><div v-for="section in ['inputs', 'processing', 'items']" :key="section"><dt>{{ t(`sources.${section}`) }}</dt><dd>{{ t(`sources.${section}Note`) }}</dd></div></dl>
  </WorkspacePage>
</template>
