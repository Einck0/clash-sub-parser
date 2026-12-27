<script setup lang="ts">
import { t } from '@/locale'

defineProps<{ tone?: 'info' | 'success' | 'warning' | 'error'; onRetry?: () => void }>()
</script>

<template>
  <div class="notice" :class="tone" :role="tone === 'error' ? 'alert' : 'status'">
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <circle cx="12" cy="12" r="9" />
      <path v-if="tone === 'success'" d="m7 12 3 3 7-7" />
      <path v-else-if="tone === 'error'" d="m8 8 8 8m0-8-8 8" />
      <path v-else-if="tone === 'warning'" d="M12 6v8m0 2v2" />
      <path v-else d="M12 6v2m0 2v8" />
    </svg>
    <div><slot /></div>
    <button v-if="onRetry" type="button" @click="onRetry()">{{ t('重试','Retry') }}</button>
  </div>
</template>
