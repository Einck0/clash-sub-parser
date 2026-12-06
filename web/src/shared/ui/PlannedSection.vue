<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ title: string; description: string }>()
const { t } = useI18n()
</script>
<template>
  <section class="planned-section"><div class="section-heading"><h2>{{ title }}</h2><span class="phase-label">{{ t('common.later') }}</span></div><slot /><p class="section-note">{{ description }}</p></section>
</template>
