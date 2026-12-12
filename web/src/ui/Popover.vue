<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useId, watch } from 'vue'
import { drawerStack } from './drawerStack'
import { uiText } from '../locales'
import { onClickOutside } from '@vueuse/core'

const props = withDefaults(
  defineProps<{
    placement?: 'bottom-end' | 'bottom-start' | 'top-end' | 'top-start'
    panelClass?: string
    label?: string
  }>(),
  { placement: 'bottom-end', panelClass: 'w-48' }
)

const isOpen = ref(false)
const triggerRef = ref<HTMLElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)
const hiddenPanelStyle = { position: 'fixed', visibility: 'hidden' }
const panelStyle = ref<Record<string, string>>(hiddenPanelStyle)
const panelId = `popover-${useId()}`
const teleportTarget = ref<Element | string>('body')
const layer = computed(() => 50 + drawerStack.value.length)

function menuItems(): HTMLElement[] {
  return Array.from(panelRef.value?.querySelectorAll<HTMLElement>('button, a[href], :is([role="menuitem"], [role="menuitemradio"])[tabindex]') || [])
    .filter((item) => !item.matches(':disabled') && !item.closest('[hidden], [inert]') && item.getAttribute('aria-disabled') !== 'true')
}
let observer: ResizeObserver | undefined
let positionFrame: number | undefined
let openingKey: 'ArrowUp' | 'ArrowDown' | undefined

function schedulePosition() {
  if (!isOpen.value || positionFrame !== undefined) return
  positionFrame = window.requestAnimationFrame(() => {
    positionFrame = undefined
    position()
  })
}

function viewport() {
  const visual = window.visualViewport
  return {
    left: visual?.offsetLeft ?? 0,
    top: visual?.offsetTop ?? 0,
    width: visual?.width ?? window.innerWidth,
    height: visual?.height ?? window.innerHeight,
  }
}

function position() {
  const trigger = triggerRef.value?.getBoundingClientRect()
  const panel = panelRef.value
  if (!trigger || !panel || !isOpen.value) return
  const view = viewport()
  const padding = 8
  const gap = 6
  const leftEdge = view.left + padding
  const rightEdge = view.left + view.width - padding
  const topEdge = view.top + padding
  const bottomEdge = view.top + view.height - padding
  if (trigger.bottom < topEdge || trigger.top > bottomEdge || trigger.right < leftEdge || trigger.left > rightEdge) {
    close(false)
    return
  }
  const width = Math.min(panel.offsetWidth, rightEdge - leftEdge)
  const height = panel.scrollHeight
  const below = Math.max(0, bottomEdge - trigger.bottom - gap)
  const above = Math.max(0, trigger.top - topEdge - gap)
  const preferTop = props.placement.startsWith('top')
  const top = preferTop ? above >= height || above > below : !(below >= height || below >= above)
  const space = top ? above : below
  const x = props.placement.endsWith('end') ? trigger.right - width : trigger.left
  panelStyle.value = {
    position: 'fixed',
    left: `${Math.max(leftEdge, Math.min(x, rightEdge - width))}px`,
    top: `${Math.max(topEdge, top ? trigger.top - gap - Math.min(height, space) : trigger.bottom + gap)}px`,
    maxWidth: `${Math.max(0, rightEdge - leftEdge)}px`,
    maxHeight: `${Math.max(0, space)}px`,
    visibility: 'visible',
  }
}

function stopPositioning() {
  observer?.disconnect()
  observer = undefined
  window.removeEventListener('scroll', schedulePosition, true)
  window.removeEventListener('resize', schedulePosition)
  window.visualViewport?.removeEventListener('resize', schedulePosition)
  window.visualViewport?.removeEventListener('scroll', schedulePosition)
  if (positionFrame !== undefined) window.cancelAnimationFrame(positionFrame)
  positionFrame = undefined
}

function focusItem(item: HTMLElement | undefined) {
  const panel = panelRef.value
  if (!panel) return
  if (!item) {
    panel.focus({ preventScroll: true })
    return
  }
  item.focus({ preventScroll: true })
  const bounds = panel.getBoundingClientRect()
  const target = item.getBoundingClientRect()
  const top = bounds.top + panel.clientTop
  const bottom = top + panel.clientHeight
  // Reveal within the menu only; scrollIntoView can also move page ancestors.
  if (target.top < top) panel.scrollTop += target.top - top
  else if (target.bottom > bottom) panel.scrollTop += target.bottom - bottom
}

function close(restoreFocus = true) {
  isOpen.value = false
  if (restoreFocus) triggerRef.value?.querySelector<HTMLElement>('button, [tabindex], a')?.focus({ preventScroll: true })
}
function open(key?: 'ArrowUp' | 'ArrowDown') {
  openingKey = key
  teleportTarget.value = triggerRef.value?.closest('dialog') || 'body'
  isOpen.value = true
}
function toggle() { isOpen.value ? close() : open() }

watch(isOpen, async (openNow) => {
  if (!openNow) {
    stopPositioning()
    panelStyle.value = hiddenPanelStyle
    return
  }
  const panel = panelRef.value
  if (!panel) return
  position()
  // Focus only after the panel is visible and its scroll height is constrained.
  await nextTick()
  if (!isOpen.value || panelRef.value !== panel) return
  window.addEventListener('scroll', schedulePosition, true)
  window.addEventListener('resize', schedulePosition)
  window.visualViewport?.addEventListener('resize', schedulePosition)
  window.visualViewport?.addEventListener('scroll', schedulePosition)
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(schedulePosition)
    observer.observe(panel)
    if (triggerRef.value) observer.observe(triggerRef.value)
  }
  const items = menuItems()
  const checked = items.find((item) => item.matches('[role="menuitemradio"][aria-checked="true"]'))
  focusItem(checked ?? (openingKey === 'ArrowUp' ? items.at(-1) : items[0]))
}, { flush: 'post' })

watch(drawerStack, () => { if (isOpen.value) close(false) })

onClickOutside(panelRef, (event) => {
  if (triggerRef.value?.contains(event.target as Node)) return
  close(false)
})
function handleKeydown(event: KeyboardEvent) {
  if (!isOpen.value) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      open(event.key)
    }
    return
  }
  if (event.key === 'Escape' || event.key === 'Tab') {
    // Let Tab reach an enclosing drawer's focus loop after returning to its trigger.
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
    }
    close(true)
    return
  }
  if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
    event.preventDefault()
    const items = menuItems()
    if (!items.length) return
    const current = items.indexOf(document.activeElement as HTMLElement)
    const index = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1
      : (current + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
    focusItem(items[index])
  }
}
onUnmounted(stopPositioning)

defineExpose({ isOpen, open, close, toggle })
</script>

<template>
  <div class="relative inline-block text-left" @keydown="handleKeydown">
    <div ref="triggerRef" class="inline-flex" @click="toggle">
      <slot name="trigger" :open="isOpen" :panel-id="panelId" />
    </div>
    <Teleport :to="teleportTarget">
      <div
        v-if="isOpen"
        ref="panelRef"
        :id="panelId"
        data-popover-panel
        class="csp-overlay action-menu rounded-lg border border-[var(--csp-border)] p-1 overflow-y-auto overscroll-contain"
        :class="panelClass"
        :style="{ ...panelStyle, zIndex: layer }"
        role="menu"
        :aria-label="label || uiText('更多操作', 'More actions')"
        aria-orientation="vertical"
        tabindex="-1"
        @keydown="handleKeydown"
      >
        <slot :close="close" />
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.action-menu :deep([role^="menuitem"]) {
  width: 100%;
  min-height: 2.5rem;
  border-radius: var(--csp-radius-sm);
  font-size: .8125rem;
  white-space: normal;
  overflow-wrap: anywhere;
}
.action-menu :deep([role^="menuitem"]:focus-visible) {
  outline-offset: -2px;
  background: var(--csp-surface-active);
}
@media (pointer: coarse), (max-width: 767px) {
  .action-menu :deep([role^="menuitem"]) { min-height: 2.75rem; }
}
</style>
