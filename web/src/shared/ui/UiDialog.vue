<script setup lang="ts">
import { DialogRoot, DialogTrigger, DialogPortal, DialogOverlay, DialogContent, DialogTitle, DialogDescription, DialogClose } from 'reka-ui'
import { XMarkIcon } from '@heroicons/vue/24/outline'
import { useI18n } from 'vue-i18n'
defineProps<{ open: boolean; title: string; description: string }>()
defineEmits<{ 'update:open': [value: boolean]; openAutoFocus: [event: Event]; closeAutoFocus: [event: Event] }>()
const { t } = useI18n()
</script>
<template>
  <DialogRoot :open="open" @update:open="$emit('update:open', $event)">
    <DialogTrigger as-child><slot name="trigger" /></DialogTrigger>
    <DialogPortal>
      <DialogOverlay class="dialog-overlay" />
      <DialogContent class="dialog-panel" @open-auto-focus="$emit('openAutoFocus', $event)" @close-auto-focus="$emit('closeAutoFocus', $event)">
        <div class="dialog-heading"><DialogTitle as="h2">{{ title }}</DialogTitle><DialogClose class="icon-button" :aria-label="t('common.close')"><XMarkIcon aria-hidden="true" /></DialogClose></div>
        <DialogDescription class="muted">{{ description }}</DialogDescription>
        <slot />
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
