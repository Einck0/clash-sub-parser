<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
import { ArrowRightIcon } from '@heroicons/vue/24/outline'
const { t } = useI18n()
</script>
<template>
  <WorkspacePage :description="t('groups.intro')">
    <PlannedSection :title="t('groups.pipeline')" :description="t('groups.pipelineNote')"><ol class="pipeline-outline"><li v-for="step in ['add', 'remove', 'filter', 'resolve']" :key="step"><span>{{ t(`groups.${step}`) }}</span><ArrowRightIcon v-if="step !== 'resolve'" aria-hidden="true" /></li></ol></PlannedSection>
    <div class="editor-outline"><PlannedSection :title="t('groups.definition')" :description="t('groups.definitionNote')" /><PlannedSection :title="t('groups.preview')" :description="t('groups.previewNote')" /></div>
    <PlannedSection :title="t('groups.order')" :description="t('groups.orderNote')" />
  </WorkspacePage>
</template>
