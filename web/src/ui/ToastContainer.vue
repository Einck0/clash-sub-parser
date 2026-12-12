<script setup lang="ts">
import { computed } from 'vue'
import {
  CheckCircleIcon,
  ExclamationCircleIcon,
  ExclamationTriangleIcon,
  InformationCircleIcon,
  XMarkIcon,
} from '@heroicons/vue/24/outline'
import { uiText } from '../locales'
import { toastStore, type ToastTone } from './toast'
import { drawerStack } from './drawerStack'

const items = computed(() => toastStore.items.value)

const toneBorder: Record<ToastTone, string> = {
  success: 'border-success/40 text-success',
  error: 'border-error/40 text-error',
  warning: 'border-warning/40 text-warning',
  info: 'border-info/40 text-info',
}
</script>

<template>
  <div
    class="csp-toast-stack fixed bottom-[max(6rem,calc(5rem+env(safe-area-inset-bottom,0px)))] md:bottom-6 right-4 sm:right-6 z-40 flex max-h-[50dvh] overflow-y-auto overscroll-contain flex-col gap-2 pointer-events-none"
    :inert="drawerStack.length > 0"
    aria-live="polite"
    aria-atomic="false"
  >
    <TransitionGroup
      enter-active-class="transition duration-200 ease-out"
      enter-from-class="transform translate-y-2 opacity-0 scale-95"
      enter-to-class="transform translate-y-0 opacity-100 scale-100"
      leave-active-class="transition duration-150 ease-in"
      leave-from-class="transform opacity-100 scale-100"
      leave-to-class="transform opacity-0 scale-95"
    >
      <div
        v-for="toast in items"
        :key="toast.id"
        class="csp-overlay pointer-events-auto flex shrink-0 items-start gap-2.5 ps-3 pe-1 py-2 rounded-lg text-base-content border"
        :class="toneBorder[toast.tone]"
        role="status"
      >
        <!-- Status accent icon -->
        <div class="shrink-0 pt-2.5" aria-hidden="true">
          <CheckCircleIcon v-if="toast.tone === 'success'" class="w-5 h-5 text-success" />
          <ExclamationCircleIcon v-else-if="toast.tone === 'error'" class="w-5 h-5 text-error" />
          <ExclamationTriangleIcon v-else-if="toast.tone === 'warning'" class="w-5 h-5 text-warning" />
          <InformationCircleIcon v-else class="w-5 h-5 text-info" />
        </div>

        <!-- Content -->
        <div class="min-w-0 flex-1 py-2">
          <p v-if="toast.title" class="font-medium text-sm text-base-content [overflow-wrap:anywhere]">
            {{ toast.title }}
          </p>
          <p class="text-[13px] text-[var(--csp-text-muted)] [overflow-wrap:anywhere] leading-relaxed">
            {{ toast.message }}
          </p>
        </div>

        <!-- Dismiss button -->
        <button
          type="button"
          class="btn btn-ghost btn-circle size-11 text-[var(--csp-text-muted)] shrink-0"
          :aria-label="uiText('关闭通知', 'Dismiss notification')"
          :title="uiText('关闭通知', 'Dismiss notification')"
          @click="toastStore.remove(toast.id)"
        >
          <XMarkIcon class="w-4 h-4" />
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>
