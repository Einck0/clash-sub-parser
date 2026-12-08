<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId, watch } from 'vue'
import {
  ExclamationTriangleIcon,
  ExclamationCircleIcon,
  InformationCircleIcon,
} from '@heroicons/vue/24/outline'
import { t, uiText } from '../locales'

interface Props {
  modelValue?: boolean
  title?: string
  message?: string
  description?: string
  confirmText?: string
  cancelText?: string
  tone?: 'danger' | 'warning' | 'primary'
  loading?: boolean
  closable?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  modelValue: false,
  title: '',
  message: '',
  description: '',
  confirmText: '',
  cancelText: '',
  tone: 'danger',
  loading: false,
  closable: true,
})

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  confirm: []
  cancel: []
}>()

const displayTitle = computed(() => props.title || t('common.confirm'))
const displayMessage = computed(() => props.message || props.description || '')
const displayConfirmText = computed(() => props.confirmText || t('common.confirm'))
const displayCancelText = computed(() => props.cancelText || t('common.cancel'))
const dialog = ref<HTMLDialogElement>()
const id = useId()
const titleId = `confirm-modal-title-${id}`
const descriptionId = `confirm-modal-description-${id}`
let previousActiveElement: HTMLElement | null = null

function restoreFocus() {
  if (previousActiveElement?.isConnected) {
    previousActiveElement.focus({ preventScroll: true })
    previousActiveElement = null
  }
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

function handleNativeClose() {
  if (!dialog.value?.open && props.modelValue) handleCancel()
}
function handleNativeCancel(event: Event) {
  event.preventDefault()
  handleCancel()
}

function handleConfirm() {
  if (props.loading) return
  emit('confirm')
}

function handleCancel() {
  if (props.loading || !props.closable) return
  emit('update:modelValue', false)
  emit('cancel')
  restoreFocus()
}

function handleBackdrop(event: MouseEvent) {
  if (props.closable && !props.loading && event.target === event.currentTarget) {
    handleCancel()
  }
}
</script>

<template>
  <dialog
    ref="dialog"
    class="modal modal-middle bg-black/40 backdrop-blur-sm"
    aria-modal="true"
    :aria-labelledby="titleId"
    :aria-describedby="displayMessage ? descriptionId : undefined"
    @click="handleBackdrop"
    @cancel="handleNativeCancel"
    @close="handleNativeClose"
  >
    <div
      class="csp-overlay modal-box relative max-w-md w-[calc(100%-2rem)] rounded-xl adaptive-surface-dialog flex flex-col text-base-content border border-[var(--csp-border-strong)] p-5 overflow-hidden"
    >
      <button
        v-if="closable"
        type="button"
        class="btn btn-ghost btn-sm btn-circle absolute right-3.5 top-3.5 z-10 text-base-content/60 hover:text-base-content"
        data-testid="confirm-modal-close"
        :aria-label="uiText('关闭对话框', 'Close dialog')"
        :disabled="loading"
        @click="handleCancel"
      >✕</button>
      <!-- Title, message and optional content share the scrollable area. Actions remain visible. -->
      <div class="flex-1 min-h-0 overflow-y-auto overscroll-contain">
        <div class="flex items-start gap-3">
          <div
            class="p-2 rounded-lg border shrink-0"
            :class="{
              'bg-error/10 text-error border-error/25': tone === 'danger',
              'bg-warning/10 text-warning border-warning/25': tone === 'warning',
              'bg-primary/10 text-primary border-primary/25': tone === 'primary',
            }"
            data-testid="confirm-modal-tone-icon"
          >
            <ExclamationTriangleIcon v-if="tone === 'danger'" class="w-5 h-5" />
            <ExclamationCircleIcon v-else-if="tone === 'warning'" class="w-5 h-5" />
            <InformationCircleIcon v-else class="w-5 h-5" />
          </div>

          <div class="min-w-0 flex-1 pr-7">
            <h2
              :id="titleId"
              class="text-base font-semibold tracking-[-0.015em] text-base-content break-words"
              data-testid="confirm-modal-title"
            >
              {{ displayTitle }}
            </h2>
            <p
              v-if="displayMessage"
              :id="descriptionId"
              class="text-xs sm:text-[13px] text-base-content/70 mt-1 leading-relaxed break-words"
              data-testid="confirm-modal-message"
            >
              {{ displayMessage }}
            </p>
          </div>
        </div>
        <div v-if="$slots.default" class="py-3"><slot /></div>
      </div>

      <!-- Action buttons -->
      <div class="modal-action mt-3 pt-3 border-t border-[var(--csp-border)] flex flex-wrap justify-end items-center gap-2 shrink-0">
        <button
          v-if="closable"
          type="button"
          class="btn btn-ghost btn-sm text-xs font-normal"
          data-testid="confirm-modal-cancel"
          :disabled="loading"
          @click="handleCancel"
        >
          {{ displayCancelText }}
        </button>
        <button
          type="button"
          class="btn btn-sm px-4 text-xs font-semibold shadow-sm"
          :class="{
            'btn-error text-error-content': tone === 'danger',
            'btn-warning text-warning-content': tone === 'warning',
            'btn-primary text-primary-content': tone === 'primary',
            loading: loading,
          }"
          data-testid="confirm-modal-confirm"
          :disabled="loading"
          @click="handleConfirm"
        >
          {{ displayConfirmText }}
        </button>
      </div>
    </div>
  </dialog>
</template>
