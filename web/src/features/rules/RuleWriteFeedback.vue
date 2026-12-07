<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import UiButton from '../../shared/ui/UiButton.vue'
import type { useRuleDesk } from './useRuleDesk'
const props = defineProps<{ desk: ReturnType<typeof useRuleDesk> }>()
const { t } = useI18n()
const { error, pending, busy, confirmed, manualRequired, readReady, verification, backfillRequested, backfillReceipt } = props.desk
const readResultAction = ref<InstanceType<typeof UiButton>>()
defineExpose({ readResultElement: () => readResultAction.value?.$el as HTMLElement | undefined })
</script>
<template>
  <div class="write-feedback" aria-live="polite">
    <p v-if="error" :class="pending || error === 'reviewed' ? 'text-caution' : 'field-error'">{{ t(`ruleDesk.errors.${error}`) }}</p>
    <p v-if="confirmed">{{ t('ruleDesk.confirmed') }}</p>
    <p v-if="backfillReceipt" data-testid="backfill-receipt">{{ t(confirmed ? 'ruleDesk.backfillConfirmed' : 'ruleDesk.backfillPending', { n: backfillReceipt.count }) }}</p>
    <p v-else-if="backfillRequested && pending">{{ t('ruleDesk.backfillReceiptMissing') }}</p>
    <UiButton v-if="pending" ref="readResultAction" :busy="busy" @click="desk.reconcile()">{{ t('ruleDesk.readAgain') }}</UiButton>
    <template v-if="pending && manualRequired">
      <p>{{ t('ruleDesk.reconcileNote') }}</p>
      <details v-if="readReady"><summary>{{ t('ruleDesk.canonicalData') }}</summary><pre>{{ JSON.stringify(verification, null, 2) }}</pre></details>
      <UiButton :disabled="busy || !readReady" @click="desk.finishReconciliation()">{{ t('ruleDesk.finishReview') }}</UiButton>
    </template>
  </div>
</template>
<style scoped>
.write-feedback { min-height: 48px; display: grid; gap: 8px; min-width: 0; }
.write-feedback > .button { justify-self: start; }
pre { overflow: auto; max-height: 300px; white-space: pre-wrap; overflow-wrap: anywhere; }
summary { cursor: pointer; }
</style>
