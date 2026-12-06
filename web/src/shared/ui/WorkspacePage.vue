<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
defineProps<{ description: string }>()
const { t } = useI18n()
const route = useRoute()
</script>
<template>
  <div class="workspace-page">
    <header class="page-heading"><h1>{{ t(String(route.meta.titleKey)) }}</h1><p>{{ description }}</p></header>
    <aside class="phase-notice"><strong>{{ t('app.framework') }}</strong><span>{{ t('app.frameworkNote') }}</span></aside>
    <slot />
  </div>
</template>
