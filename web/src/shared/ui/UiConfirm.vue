<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import UiDialog from './UiDialog.vue'
import UiButton from './UiButton.vue'
import { focusUsable } from '../forms/useInlineEditorFocus'
const props = defineProps<{ open: boolean; title: string; description: string; busy?: boolean; confirmLabel?: string; returnFocus?: { origin?: HTMLElement; fallback?: HTMLElement } }>()
defineEmits<{ 'update:open': [value: boolean]; confirm: [] }>()
const { t } = useI18n()
const cancelButton = ref<InstanceType<typeof UiButton>>()
function focusCancel(event: Event) {
  const button = cancelButton.value?.$el as HTMLButtonElement | undefined
  if (button && !button.disabled) { event.preventDefault(); button.focus() }
}
function restoreFocus(event: Event) {
  if (!props.returnFocus) return
  // Deletion can remove the origin before the confirmation finishes closing.
  event.preventDefault()
  if (!focusUsable(props.returnFocus.origin)) focusUsable(props.returnFocus.fallback)
}
</script>
<template>
  <UiDialog :open="open" :title="title" :description="description" @open-auto-focus="focusCancel" @close-auto-focus="restoreFocus" @update:open="!busy && $emit('update:open', $event)">
    <slot />
    <div class="form-actions"><UiButton ref="cancelButton" :disabled="busy" @click="$emit('update:open', false)">{{ t('common.cancel') }}</UiButton><UiButton variant="primary" :busy="busy" @click="$emit('confirm')">{{ confirmLabel || t('common.confirm') }}</UiButton></div>
  </UiDialog>
</template>
