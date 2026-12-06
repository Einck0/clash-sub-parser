<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
const { t } = useI18n()
</script>
<template>
  <WorkspacePage :description="t('rules.intro')">
    <div class="rules-outline"><PlannedSection :title="t('rules.categories')" :description="t('rules.categoriesNote')" /><PlannedSection :title="t('rules.ordered')" :description="t('rules.orderedNote')"><ul class="column-outline rule-columns" aria-hidden="true"><li v-for="column in ['match', 'target', 'enabled', 'position']" :key="column">{{ t(`rules.columns.${column}`) }}</li></ul></PlannedSection></div>
    <PlannedSection :title="t('rules.validation')" :description="t('rules.validationNote')" />
  </WorkspacePage>
</template>
