<script setup lang="ts">
import { computed, useId } from 'vue'
import { useNativeDialog } from './useNativeDialog'
import {
  ExclamationTriangleIcon,
  ExclamationCircleIcon,
  InformationCircleIcon,
  XMarkIcon,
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
const { dialog, onNativeClose } = useNativeDialog(() => props.modelValue, handleCancel)
const id = useId()
const titleId = `confirm-modal-title-${id}`
const descriptionId = `confirm-modal-description-${id}`

function handleConfirm() {
  if (props.loading) return
  emit('confirm')
}

function handleCancel() {
  if (props.loading || !props.closable) return
  emit('update:modelValue', false)
  emit('cancel')
}
</script>

<template>
  <dialog
    ref="dialog"
    class="modal modal-middle bg-slate-950/35"
    :aria-busy="loading"
    aria-modal="true"
    :aria-labelledby="titleId"
    :aria-describedby="displayMessage ? descriptionId : undefined"
    @click.self="handleCancel"
    @cancel.prevent="handleCancel"
    @close="onNativeClose"
  >
    <div
      class="csp-overlay modal-box max-w-md w-[calc(100%-2rem)] rounded-lg adaptive-surface-dialog flex flex-col text-base-content p-0 overflow-hidden [overflow-wrap:anywhere]"
    >
      <div class="flex-1 min-h-0 overflow-y-auto overscroll-contain px-5 py-4">
        <div class="flex items-center gap-2">
          <div
            class="shrink-0"
            :class="{
              'text-error': tone === 'danger',
              'text-warning': tone === 'warning',
              'text-primary': tone === 'primary',
            }"
            data-testid="confirm-modal-tone-icon"
          >
            <ExclamationTriangleIcon v-if="tone === 'danger'" class="w-5 h-5" />
            <ExclamationCircleIcon v-else-if="tone === 'warning'" class="w-5 h-5" />
            <InformationCircleIcon v-else class="w-5 h-5" />
          </div>

          <h2 :id="titleId" class="csp-section-title min-w-0 flex-1" data-testid="confirm-modal-title">{{ displayTitle }}</h2>
          <button v-if="closable" type="button" class="btn btn-ghost btn-circle size-11 shrink-0" data-testid="confirm-modal-close"
            :aria-label="uiText('关闭对话框', 'Close dialog')" :title="uiText('关闭对话框', 'Close dialog')" :disabled="loading" @click="handleCancel">
            <XMarkIcon class="size-5" />
          </button>
        </div>
        <p v-if="displayMessage" :id="descriptionId" class="mt-2 text-[var(--csp-text-muted)] leading-relaxed break-words" data-testid="confirm-modal-message">{{ displayMessage }}</p>
        <div v-if="$slots.default" class="py-3"><slot /></div>
      </div>

      <div class="modal-action m-0 px-4 py-3 max-h-[40dvh] overflow-y-auto bg-[var(--csp-surface-muted)] flex flex-wrap justify-end items-center gap-2 shrink-0">
        <button
          v-if="closable"
          type="button"
          class="btn btn-ghost min-h-11 max-w-full h-auto py-2"
          autofocus
          data-testid="confirm-modal-cancel"
          :disabled="loading"
          @click="handleCancel"
        >
          {{ displayCancelText }}
        </button>
        <button
          type="button"
          class="btn min-h-11 max-w-full h-auto py-2"
          :class="{
            'btn-error text-error-content': tone === 'danger',
            'btn-warning text-warning-content': tone === 'warning',
            'btn-primary text-primary-content': tone === 'primary',
          }"
          data-testid="confirm-modal-confirm"
          :disabled="loading"
          @click="handleConfirm"
        >
          <span v-if="loading" class="loading loading-spinner loading-xs" aria-hidden="true" />
          {{ displayConfirmText }}
        </button>
      </div>
    </div>
  </dialog>
</template>
