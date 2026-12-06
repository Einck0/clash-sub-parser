<script setup lang="ts">
import { computed } from 'vue'
import { ApiError } from '../api/transport'
import { useI18n } from 'vue-i18n'
import UiButton from './UiButton.vue'
const props = withDefaults(defineProps<{ pending?: boolean; fetching?: boolean; error?: unknown; hasData?: boolean; empty?: boolean }>(), { hasData: false })
const requestId = computed(() => props.error instanceof ApiError ? props.error.requestId : undefined)
defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>
<template>
  <div class="query-region" :aria-busy="fetching || pending || undefined">
    <div class="confirmation-slot" role="status" aria-live="polite">
      <span v-if="error" class="text-caution">{{ t(hasData ? 'common.retained' : 'common.unavailable') }}</span>
      <span v-else-if="pending && !hasData">{{ t('common.loading') }}</span>
      <span v-else-if="fetching">{{ t('common.refreshing') }}</span>
      <span v-else-if="hasData">{{ t('common.current') }}</span>
      <span v-if="error && requestId" class="request-id">{{ t('common.requestId') }}: <code>{{ requestId }}</code></span>
      <UiButton v-if="error" :busy="fetching" @click="$emit('retry')">{{ t('common.retry') }}</UiButton>
    </div>
    <div v-if="hasData" class="query-content"><p v-if="empty" class="empty-state">{{ t('common.empty') }}</p><slot v-else /></div>
    <div v-else class="query-placeholder" aria-hidden="true"></div>
  </div>
</template>
