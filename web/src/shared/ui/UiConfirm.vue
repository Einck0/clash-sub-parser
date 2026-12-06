<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import UiDialog from './UiDialog.vue'
import UiButton from './UiButton.vue'
defineProps<{ open: boolean; title: string; description: string; busy?: boolean; confirmLabel?: string }>()
defineEmits<{ 'update:open': [value: boolean]; confirm: [] }>()
const { t } = useI18n()
</script>
<template>
  <UiDialog :open="open" :title="title" :description="description" @update:open="!busy && $emit('update:open', $event)">
    <slot />
    <div class="form-actions"><UiButton :disabled="busy" @click="$emit('update:open', false)">{{ t('common.cancel') }}</UiButton><UiButton variant="primary" :busy="busy" @click="$emit('confirm')">{{ confirmLabel || t('common.confirm') }}</UiButton></div>
  </UiDialog>
</template>
