import { onScopeDispose, watch, type Ref } from 'vue'

interface Layer {
  root: HTMLElement
  previous: HTMLElement | null
  close: () => void
}
const layers: Layer[] = []
const blocked = new Set<HTMLElement>()
const focusable = 'button,a[href],input,select,textarea,summary,[tabindex],[contenteditable="true"]'

// Navigation can happen while a confirmation still owns focus. Remember its
// original page trigger, not the soon-to-be-removed teleported submit button.
export function layerReturnFocus() {
  return layers.find(layer => layer.previous?.isConnected && !layers.some(entry => entry.root.contains(layer.previous)))?.previous ?? null
}

function candidates(root: HTMLElement) {
  return Array.from(root.querySelectorAll<HTMLElement>(focusable)).filter(el =>
    el.tabIndex >= 0 && !el.matches(':disabled,input[type="hidden"]') &&
    !el.closest('[hidden],[inert]') && window.getComputedStyle(el).display !== 'none')
}
function first(root: HTMLElement) {
  return root.querySelector<HTMLElement>('[data-initial]:not(:disabled)') ?? candidates(root)[0] ?? root
}
function key(event: KeyboardEvent) {
  const current = layers.at(-1)
  if (!current || event.isComposing) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    if (!event.repeat) current.close()
  } else if (event.key === 'Tab') {
    const controls = candidates(current.root)
    const index = controls.findIndex(el => el === document.activeElement)
    if (index === -1 || (event.shiftKey ? index === 0 : index === controls.length - 1)) {
      event.preventDefault()
      const destination = event.shiftKey ? controls.at(-1) : controls[0]
      ;(destination ?? current.root).focus()
    }
  }
}
function contain(event: FocusEvent) {
  const current = layers.at(-1)
  if (current && event.target instanceof Node && !current.root.contains(event.target)) {
    first(current.root).focus({ preventScroll: true })
  }
}
function sync() {
  for (const el of blocked) el.removeAttribute('inert')
  blocked.clear()
  const current = layers.at(-1)
  layers.forEach(({ root }, index) => { root.style.zIndex = String(1000 + index) })
  document.documentElement.classList.toggle('layer-active', !!current)
  if (!current) {
    document.removeEventListener('keydown', key, true)
    document.removeEventListener('focusin', contain, true)
    return
  }
  document.addEventListener('keydown', key, true)
  document.addEventListener('focusin', contain, true)
  for (const el of document.body.children) {
    if (!(el instanceof HTMLElement) || el.contains(current.root) || el.hasAttribute('inert')) continue
    el.setAttribute('inert', '')
    blocked.add(el)
  }
}

function activate(root: HTMLElement, close: () => void, anchor?: HTMLElement | null) {
  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const layer: Layer = { root, previous: anchor ?? previous, close }
  const viewport = window.visualViewport
  const shield = layers.findIndex(entry => entry.root.classList.contains('session-shield'))
  if (shield < 0) layers.push(layer)
  else layers.splice(shield, 0, layer)
  sync()
  const position = () => {
    const height = viewport?.height ?? window.innerHeight
    const width = viewport?.width ?? window.innerWidth
    const left = viewport?.offsetLeft ?? 0
    const top = viewport?.offsetTop ?? 0
    Object.assign(root.style, { width: `${width}px`, height: `${height}px`, left: `${left}px`, top: `${top}px` })
    if (!anchor || width < 672 || height < 420) {
      root.classList.remove('anchored')
      return
    }
    const box = anchor.getBoundingClientRect()
    const above = box.top - top - 12
    const below = height - (box.bottom - top) - 12
    if (Math.max(above, below) < 240 || box.bottom < top || box.top > top + height) {
      root.classList.remove('anchored')
      return
    }
    const flip = below < 360 && above > below
    const panelWidth = Math.min(width - 24, Math.max(box.width, 336))
    root.classList.add('anchored')
    root.style.setProperty('--panel-width', `${panelWidth}px`)
    root.style.setProperty('--panel-height', `${flip ? above : below}px`)
    root.style.setProperty('--panel-x', `${Math.max(12, Math.min(width - panelWidth - 12, box.left - left))}px`)
    root.style.setProperty('--panel-top', flip ? 'auto' : `${Math.max(12, box.bottom - top + 4)}px`)
    root.style.setProperty('--panel-bottom', flip ? `${Math.max(12, height - box.top + top + 4)}px` : 'auto')
  }
  position()
  window.addEventListener('resize', position)
  viewport?.addEventListener('resize', position)
  viewport?.addEventListener('scroll', position)
  if (layers.at(-1) === layer) first(root).focus({ preventScroll: true })
  return () => {
    window.removeEventListener('resize', position)
    viewport?.removeEventListener('resize', position)
    viewport?.removeEventListener('scroll', position)
    const index = layers.indexOf(layer)
    const isTop = index === layers.length - 1
    if (index < 0) return
    layers.splice(index, 1)
    sync()
    if (!isTop) return
    const next = layers.at(-1)
    const fallback = next ? first(next.root) : document.querySelector<HTMLElement>('main')
    const button = layer.previous
    const restore = button?.isConnected && !button.matches(':disabled,body') && !button.closest('[inert]') ? button : fallback
    restore?.focus({ preventScroll: true })
  }
}

// Every layer is a direct child of body. Stack order follows activation, not component depth.
export function useLayer(root: Ref<HTMLElement | null>, close: () => void, anchor?: () => HTMLElement | null) {
  const stop = watch(root, (el, _, cleanup) => {
    if (el) cleanup(activate(el, close, anchor?.()))
  }, { flush: 'post' })
  onScopeDispose(stop)
}
