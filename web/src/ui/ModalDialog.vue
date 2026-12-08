<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, useId, watch } from 'vue'
import { uiText } from '../locales'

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
const dialog = ref<HTMLDialogElement>()
const id = useId()
const titleId = `modal-dialog-title-${id}`
const descriptionId = `modal-dialog-desc-${id}`
let previousActiveElement: HTMLElement | null = null

function restoreFocus() {
  if (previousActiveElement?.isConnected) {
    previousActiveElement.focus({ preventScroll: true })
    previousActiveElement = null
  }
}

function close() {
  if (props.modelValue) emit('update:modelValue', false)
}

function onNativeClose() {
  // A parent-controlled close already updated modelValue; do not request it twice.
  if (!dialog.value?.open) close()
}

function onBackdrop(event: MouseEvent) {
  if (props.closeOnBackdrop && event.target === event.currentTarget) {
    close()
  }
}

function onCancel(event: Event) {
  event.preventDefault()
  close()
}

async function syncDialog(open: boolean) {
  await nextTick()
  if (!dialog.value || open !== props.modelValue) return
  if (open) {
    if (typeof document !== 'undefined' && document.activeElement instanceof HTMLElement) {
      previousActiveElement = document.activeElement
    }
    if (!dialog.value.open) dialog.value.showModal()
  } else {
    if (dialog.value.open) dialog.value.close()
    restoreFocus()
  }
}

watch(() => props.modelValue, syncDialog)
onMounted(() => syncDialog(props.modelValue))
onUnmounted(restoreFocus)
</script>

<template>
  <dialog
    ref="dialog"
    class="modal"
    aria-modal="true"
    :aria-labelledby="title ? titleId : undefined"
    :aria-describedby="description ? descriptionId : undefined"
    @cancel="onCancel"
    @close="onNativeClose"
    @click="onBackdrop"
  >
    <div class="csp-overlay modal-box relative w-[calc(100%-2rem)] max-w-lg rounded-xl border border-[var(--csp-border-strong)] adaptive-surface-dialog flex flex-col p-0 overflow-hidden">
      <button
        type="button"
        class="btn btn-ghost btn-sm btn-circle absolute right-3.5 top-3.5 z-10"
        data-testid="modal-dialog-close"
        :aria-label="uiText('关闭对话框', 'Close dialog')"
        @click="close"
      >
        ✕
      </button>
      <div class="flex-1 min-h-0 overflow-y-auto overscroll-contain">
        <div class="flex items-start justify-between gap-4 px-5 py-4 pr-14 border-b border-[var(--csp-border)]">
          <div class="min-w-0 flex-1">
            <h2 :id="titleId" class="text-base font-semibold tracking-[-0.015em] break-words">{{ title }}</h2>
            <p v-if="description" :id="descriptionId" class="mt-0.5 text-xs text-base-content/65 break-words">{{ description }}</p>
          </div>
        </div>
        <div class="p-4 md:p-5 min-w-0"><slot /></div>
      </div>
      <div v-if="$slots.footer" class="modal-action flex flex-wrap shrink-0 m-0 px-4 md:px-5 py-3 border-t border-[var(--csp-border)] bg-[var(--csp-surface-muted)]">
        <slot name="footer" />
      </div>
    </div>
  </dialog>
</template>
