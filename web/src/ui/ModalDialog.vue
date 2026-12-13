<script setup lang="ts">
import { useId } from 'vue'
import { XMarkIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../locales'
import { useNativeDialog } from './useNativeDialog'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title?: string
    description?: string
    closeOnBackdrop?: boolean
  }>(),
  { closeOnBackdrop: true }
)

const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()
const { dialog, onNativeClose } = useNativeDialog(() => props.modelValue, close)
const id = useId()
const titleId = `modal-dialog-title-${id}`
const descriptionId = `modal-dialog-desc-${id}`

function close() {
  if (props.modelValue) emit('update:modelValue', false)
}
</script>

<template>
  <dialog
    ref="dialog"
    class="modal modal-middle bg-slate-950/35"
    aria-modal="true"
    :aria-labelledby="title ? titleId : undefined"
    :aria-describedby="description ? descriptionId : undefined"
    @cancel.prevent="close"
    @close="onNativeClose"
    @click.self="closeOnBackdrop && close()"
  >
    <div class="csp-overlay modal-box w-[calc(100%-2rem)] max-w-lg rounded-lg adaptive-surface-dialog flex flex-col p-0 overflow-hidden [overflow-wrap:anywhere]">
      <div class="flex-1 min-h-0 overflow-y-auto overscroll-contain">
        <header class="flex items-start justify-between gap-3 ps-4 pe-2 py-2 border-b border-[var(--csp-border)]">
          <div class="min-w-0 flex-1">
            <h2 :id="titleId" class="csp-section-title py-2.5">{{ title }}</h2>
            <p v-if="description" :id="descriptionId" class="pb-2 text-[13px] text-[var(--csp-text-muted)]">{{ description }}</p>
          </div>
          <button type="button" class="btn btn-ghost btn-circle size-11 shrink-0" data-testid="modal-dialog-close"
            :aria-label="uiText('关闭对话框', 'Close dialog')" :title="uiText('关闭对话框', 'Close dialog')" @click="close">
            <XMarkIcon class="size-5" />
          </button>
        </header>
        <div class="p-4 md:p-5 min-w-0"><slot /></div>
      </div>
      <div v-if="$slots.footer" class="modal-action flex flex-wrap gap-2 shrink-0 max-h-[40dvh] overflow-y-auto m-0 px-4 md:px-5 py-3 border-t border-[var(--csp-border)] bg-[var(--csp-surface-muted)]">
        <slot name="footer" />
      </div>
    </div>
  </dialog>
</template>

<style scoped>
@media (pointer: coarse), (max-width: 767px) {
  .modal-box :deep(:is(.btn, .input, .select)) { min-height: 2.75rem; }
  .modal-box :deep(:is(.input, .select, .textarea)) { font-size: 1rem; }
}
</style>
