import { nextTick, ref, watch, type Ref } from 'vue'

export function focusUsable(element: HTMLElement | undefined): boolean {
  if (!element?.isConnected || element.matches(':disabled') || element.closest('[hidden], [inert], [aria-hidden="true"], [aria-disabled="true"]')) return false
  const visibility = getComputedStyle(element).visibility
  if (visibility === 'hidden' || visibility === 'collapse') return false
  for (let parent: HTMLElement | null = element; parent; parent = parent.parentElement) {
    if (getComputedStyle(parent).display === 'none') return false
  }
  element.focus()
  return document.activeElement === element
}

/** Inline editors need the same entry and return focus contract as dialogs. */
export function useInlineEditorFocus(open: Ref<boolean>, fallback: () => HTMLElement | undefined) {
  const heading = ref<HTMLElement>()
  let trigger: HTMLElement | undefined

  async function enter(event?: Event) {
    if (event?.currentTarget instanceof HTMLElement) trigger = event.currentTarget
    await nextTick()
    // Native focus also brings an editor below long category lists into view.
    if (open.value) heading.value?.focus()
  }

  watch(open, visible => {
    // Canonical saves can remove the old row from the active category or search.
    if (!visible && !focusUsable(trigger)) focusUsable(fallback())
  }, { flush: 'post' })

  return { heading, enter }
}
