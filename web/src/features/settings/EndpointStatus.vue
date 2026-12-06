<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import UiButton from '../../shared/ui/UiButton.vue'
defineProps<{ loaded: boolean; dirty: boolean; busy: boolean; accepted: boolean; error: string; notice: string; serverCopy?: unknown; invalid?: boolean }>()
defineEmits<{ save: []; reload: []; confirm: []; adopt: [] }>()
const { t } = useI18n()
</script>
<template>
  <div class="endpoint-status">
    <p class="muted" aria-live="polite">{{ t(busy ? 'settingsDesk.busy' : dirty ? 'settingsDesk.draft' : loaded ? 'settingsDesk.saved' : 'settingsDesk.unknown') }}</p>
    <p v-if="error" role="alert" class="field-error">{{ t(`settingsDesk.errors.${error}`) }}</p><p v-if="notice && !dirty" role="status">{{ t(`settingsDesk.notices.${notice}`) }}</p>
    <div class="endpoint-actions"><UiButton v-if="!accepted" variant="primary" :disabled="!loaded || busy || invalid" @click="$emit('save')">{{ t('settingsDesk.save') }}</UiButton><UiButton v-else variant="primary" :disabled="busy" @click="$emit('confirm')">{{ t('settingsDesk.confirm') }}</UiButton><UiButton :disabled="busy" @click="$emit('reload')">{{ t('settingsDesk.reload') }}</UiButton></div>
    <template v-if="serverCopy"><pre>{{ JSON.stringify(serverCopy, null, 2) }}</pre><UiButton :disabled="busy" @click="$emit('adopt')">{{ t('settingsDesk.adopt') }}</UiButton></template>
  </div>
</template>
<style scoped>
.endpoint-status { display: grid; gap: 10px; } .endpoint-actions { display: flex; gap: 8px; flex-wrap: wrap; } pre { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 320px; overflow: auto; font: 13px/1.6 var(--font-code); }
</style>
