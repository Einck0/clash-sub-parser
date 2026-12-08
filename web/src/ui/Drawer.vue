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
      'a[href], button, input, select, textarea, [tabindex]'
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
      <!-- 40% soft backdrop blur overlay -->
      <div
        class="fixed inset-0 bg-black/40 backdrop-blur-sm transition-opacity"
        aria-hidden="true"
        data-testid="drawer-backdrop"
        @click="close"
      />

      <!-- Drawer Content Container: Bottom Sheet on Mobile, Right Panel on Desktop -->
      <aside
        ref="panelRef"
        data-drawer-panel
        :inert="!isTopmost"
        class="csp-overlay relative z-10 flex flex-col w-full text-base-content border-t md:border-t-0 md:border-l rounded-t-xl md:rounded-l-xl md:rounded-tr-none md:fixed md:inset-y-0 md:right-0 adaptive-surface-sheet md:max-h-full overflow-hidden"
        :class="widthClass"
        role="dialog"
        :aria-modal="isTopmost ? 'true' : undefined"
        :aria-labelledby="titleId"
        :aria-describedby="description ? descriptionId : undefined"
      >
        <!-- Mobile touch grab handle -->
        <div class="md:hidden flex justify-center py-2 shrink-0 select-none">
          <span class="w-12 h-1.5 rounded-full bg-base-content/25" />
        </div>

        <!-- Drawer Header -->
        <div class="flex items-start justify-between gap-4 px-4 md:px-5 pt-2.5 md:pt-4 pb-3 border-b border-[var(--csp-border)] shrink min-h-0 overflow-y-auto">
          <div class="min-w-0 flex-1">
            <h3 :id="titleId" class="text-base md:text-[17px] font-semibold tracking-[-0.015em] break-words text-base-content">
              {{ title }}
            </h3>
            <p v-if="description" :id="descriptionId" class="text-xs text-base-content/65 mt-0.5 break-words">
              {{ description }}
            </p>
          </div>
          <button
            ref="closeBtnRef"
            type="button"
            class="btn btn-ghost btn-circle btn-sm shrink-0 sticky top-0 touch-manipulation hover:bg-base-300/60"
            data-testid="drawer-close"
            :aria-label="uiText('关闭面板', 'Close drawer')"
            @click="close"
          >
            <XMarkIcon class="w-4 h-4" />
          </button>
        </div>

        <!-- Drawer Scrollable Body -->
        <div class="flex-1 min-h-0 overflow-y-auto p-4 md:p-5 space-y-4 overscroll-contain">
          <slot />
        </div>

        <!-- Drawer Optional Footer -->
        <div v-if="$slots.footer" class="px-4 md:px-5 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom,0px))] md:pb-3.5 border-t border-[var(--csp-border)] bg-[var(--csp-surface-muted)] shrink-0 flex flex-wrap gap-2">
          <slot name="footer" />
        </div>
      </aside>
    </div>
  </Teleport>
</template>
