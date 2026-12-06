<script setup lang="ts">
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
</script>
<template><section class="workspace-page"><h1>{{ t('app.notFound') }}</h1><p>{{ t('app.notFoundNote') }}</p><RouterLink class="text-link" to="/nodes">{{ t('app.goNodes') }}</RouterLink></section></template>
