<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
const { t } = useI18n()
</script>
<template>
  <WorkspacePage :description="t('dns.intro')">
    <PlannedSection :title="t('dns.editor')" :description="t('dns.editorNote')"><div class="editor-modes"><span>{{ t('dns.visual') }}</span><span>{{ t('dns.yaml') }}</span></div><dl class="definition-list"><div v-for="section in ['resolvers', 'behavior']" :key="section"><dt>{{ t(`dns.${section}`) }}</dt><dd>{{ t(`dns.${section}Note`) }}</dd></div></dl></PlannedSection>
    <PlannedSection :title="t('dns.effect')" :description="t('dns.effectNote')" />
  </WorkspacePage>
</template>
