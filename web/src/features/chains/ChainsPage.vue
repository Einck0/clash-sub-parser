<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ArrowRightIcon } from '@heroicons/vue/24/outline'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
const { t } = useI18n()
</script>
<template>
  <WorkspacePage :description="t('chains.intro')">
    <PlannedSection :title="t('chains.bindings')" :description="t('chains.bindingNote')"><div class="chain-outline"><span>{{ t('chains.target') }}</span><ArrowRightIcon aria-hidden="true" /><span>{{ t('chains.relay') }}</span><span class="muted">{{ t('chains.priority') }}</span></div></PlannedSection>
    <div class="workspace-split"><PlannedSection :title="t('chains.precedence')" :description="t('chains.precedenceNote')" /><PlannedSection :title="t('chains.effects')" :description="t('chains.effectsNote')" /></div>
  </WorkspacePage>
</template>
