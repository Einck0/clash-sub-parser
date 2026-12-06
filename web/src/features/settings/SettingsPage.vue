<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { computed } from 'vue'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import PlannedSection from '../../shared/ui/PlannedSection.vue'
import PreferenceControls from '../../shared/ui/PreferenceControls.vue'
import ProbeCapabilities from '../probes/ProbeCapabilities.vue'
import { useServices } from '../../shared/services'
import { settingsSections } from './sections'
const { t } = useI18n()
const route = useRoute()
const { session } = useServices()
const section = computed(() => String(route.params.section || 'connection'))
</script>
<template>
  <WorkspacePage :description="t('settings.intro')">
    <nav class="section-nav" :aria-label="t('nav.settings')"><RouterLink v-for="item in settingsSections" :key="item" :to="`/settings/${item}`" :aria-current="section === item ? 'page' : undefined">{{ t(`settings.${item}`) }}</RouterLink></nav>
    <section v-if="section === 'appearance'" class="appearance-section"><h2>{{ t('settings.appearanceTitle') }}</h2><p>{{ t('settings.appearanceNote') }}</p><PreferenceControls /><p class="muted">{{ t('appearance.saved') }}</p></section>
    <template v-else>
      <PlannedSection :title="t(`settings.${section}Title`)" :description="t(`settings.${section}Note`)" />
      <ProbeCapabilities v-if="section === 'probes'" />
      <dl v-if="section === 'security'" class="definition-list"><div><dt>{{ t('settings.securityCurrent') }}</dt><dd>{{ t(session.status.value?.mode === 'open' ? 'app.openMode' : 'app.protectedMode') }}</dd></div></dl>
    </template>
  </WorkspacePage>
</template>
