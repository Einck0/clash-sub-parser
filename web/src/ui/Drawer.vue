<script setup lang="ts">
import { computed, nextTick, ref, useId, watch, onMounted, onUnmounted } from 'vue'
import { drawerStack, openDrawer, removeDrawer } from './drawerStack'
import { XMarkIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../locales'
import { useBodyScrollLock } from '../composables/useBodyScrollLock'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title?: string
    description?: string
    widthClass?: string
  }>(),
  {
    title: '',
    description: '',
    widthClass: 'md:max-w-2xl',
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'close'): void
}>()

const instanceId = useId()
const titleId = `drawer-title-${instanceId}`
const descriptionId = `drawer-desc-${instanceId}`
const stackId = Symbol('drawer')
const isTopmost = computed(() => drawerStack.value.at(-1) === stackId)
const layer = computed(() => 50 + Math.max(0, drawerStack.value.indexOf(stackId)))
let previousActiveElement: HTMLElement | null = null
const closeBtnRef = ref<HTMLButtonElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)

function restoreFocus() {
  const panels = document.querySelectorAll<HTMLElement>('[data-drawer-panel]:not([inert])')
  const activePanel = panels[panels.length - 1]
  if (!document.querySelector('dialog[open]')) {
    if (previousActiveElement?.isConnected && (!activePanel || activePanel.contains(previousActiveElement))) {
      previousActiveElement.focus({ preventScroll: true })
    } else {
      activePanel?.querySelector<HTMLElement>('button')?.focus({ preventScroll: true })
    }
  }
  previousActiveElement = null
}

function close() {
  if (!isTopmost.value || !props.modelValue || document.querySelector('dialog[open]')) return
  emit('update:modelValue', false)
  emit('close')
}

function handleKeydown(e: KeyboardEvent) {
  if (e.defaultPrevented || !props.modelValue || !isTopmost.value || !panelRef.value || document.querySelector('dialog[open]')) return

  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    close()
  } else if (e.key === 'Tab') {
    if (document.activeElement instanceof HTMLElement && document.activeElement.closest('[data-popover-panel]')) return
    const focusable = Array.from(panelRef.value.querySelectorAll<HTMLElement>(
      'a[href], button, input, select, textarea, summary, [contenteditable="true"], [tabindex]'
    )).filter((element) => element.tabIndex >= 0 && !element.matches(':disabled') &&
      !element.closest('[hidden], [inert]') && element.getClientRects().length > 0 &&
      getComputedStyle(element).visibility !== 'hidden')
    const first = focusable[0] || closeBtnRef.value
    const last = focusable[focusable.length - 1] || first
    const active = document.activeElement
    if (!panelRef.value.contains(active) || (e.shiftKey ? active === first : active === last)) {
      e.preventDefault()
      const target = e.shiftKey ? last : first
      target?.focus()
    }
  }
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('keydown', handleKeydown)
  }
})

onUnmounted(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', handleKeydown)
  }
  if (removeDrawer(stackId)) void nextTick(restoreFocus)
})

useBodyScrollLock(() => props.modelValue)

watch(
  () => props.modelValue,
  async (val) => {
    if (val) {
      openDrawer(stackId)
      if (typeof document !== 'undefined' && document.activeElement instanceof HTMLElement) {
        previousActiveElement = document.activeElement
      }
      await nextTick()
      if (props.modelValue && isTopmost.value && !document.querySelector('dialog[open]')) {
        closeBtnRef.value?.focus({ preventScroll: true })
      }
    } else if (removeDrawer(stackId)) {
      await nextTick()
      restoreFocus()
    }
  },
  { immediate: true, flush: 'post' }
)
</script>

<template>
  <Teleport to="body">
    <div v-if="modelValue" class="fixed inset-0 flex flex-col justify-end md:justify-center" :style="{ zIndex: layer }" :inert="!isTopmost">
      <div
        class="fixed inset-0 bg-black/40 backdrop-blur-sm"
        aria-hidden="true"
        data-testid="drawer-backdrop"
        @click="close"
      />

      <aside
        ref="panelRef"
        data-drawer-panel
        :inert="!isTopmost"
        class="csp-overlay relative z-10 flex flex-col min-w-0 w-full text-base-content rounded-t-lg md:rounded-l-lg md:rounded-tr-none md:fixed md:inset-y-0 md:right-0 adaptive-surface-sheet md:max-h-full overflow-hidden [overflow-wrap:anywhere]"
        :class="widthClass"
        role="dialog"
        :aria-modal="isTopmost ? 'true' : undefined"
        :aria-labelledby="titleId"
        :aria-describedby="description ? descriptionId : undefined"
      >
        <div class="md:hidden flex justify-center pt-2 shrink-0 select-none" aria-hidden="true">
          <span class="w-12 h-1.5 rounded-full bg-base-content/20" />
        </div>
        <header class="flex items-start justify-between gap-3 ps-4 md:ps-5 pe-2 py-2 md:pt-[max(.5rem,var(--app-safe-top))] border-b border-[var(--csp-border)] shrink-0 max-h-[33dvh] overflow-y-auto overscroll-contain">
          <div class="min-w-0 flex-1 py-2.5">
            <h2 :id="titleId" class="csp-section-title break-words">
              {{ title }}
            </h2>
            <p v-if="description" :id="descriptionId" class="text-[13px] text-[var(--csp-text-muted)] mt-1 break-words">
              {{ description }}
            </p>
          </div>
          <button
            ref="closeBtnRef"
            type="button"
            class="btn btn-ghost btn-circle size-11 shrink-0 sticky top-0 touch-manipulation"
            data-testid="drawer-close"
            :aria-label="uiText('关闭面板', 'Close drawer')"
            :title="uiText('关闭面板', 'Close drawer')"
            @click="close"
          >
            <XMarkIcon class="size-5" />
          </button>
        </header>

        <div class="flex-1 min-h-0 overflow-y-auto p-4 md:p-5 space-y-4 overscroll-contain" :class="{ 'pb-[max(1rem,var(--app-safe-bottom))]': !$slots.footer }">
          <slot />
        </div>

        <footer v-if="$slots.footer" class="px-4 md:px-5 py-3 pb-[max(.75rem,var(--app-safe-bottom))] border-t border-[var(--csp-border)] bg-[var(--csp-surface-muted)] shrink-0 max-h-[38dvh] overflow-y-auto overscroll-contain flex flex-wrap gap-2">
          <slot name="footer" />
        </footer>
      </aside>
    </div>
  </Teleport>
</template>

<style scoped>
@media (pointer: coarse), (max-width: 767px) {
  [data-drawer-panel] :deep(:is(.btn, .input, .select)) { min-height: 2.75rem; }
  [data-drawer-panel] :deep(:is(.input, .select, .textarea)) { font-size: 1rem; }
}
</style>
