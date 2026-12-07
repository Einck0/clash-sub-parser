// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, vShow, withDirectives, type App } from 'vue'
import { useInlineEditorFocus } from './useInlineEditorFocus'

let app: App | undefined
let host: HTMLElement | undefined
function mountFocus() {
  host = document.createElement('div'); document.body.append(host)
  const originScope = document.createElement('div')
  const origin = document.createElement('button'); origin.textContent = 'Edit object'; originScope.append(origin)
  const fallback = document.createElement('button'); fallback.textContent = 'New object'
  const heading = document.createElement('h2'); heading.tabIndex = -1; heading.textContent = 'Editing object'
  const root = document.createElement('div'); host.append(originScope, fallback, heading, root)
  const open = ref(false), getFallback = vi.fn(() => fallback)
  let focus!: ReturnType<typeof useInlineEditorFocus>
  app = createApp(defineComponent({ setup() {
    focus = useInlineEditorFocus(open, getFallback)
    focus.heading.value = heading
    return () => h('div')
  } }))
  app.mount(root)
  origin.addEventListener('click', event => { open.value = true; void focus.enter(event) })
  return { origin, originScope, fallback, heading, open, getFallback }
}
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; vi.restoreAllMocks() })

it('keeps the exact usable origin rather than replacing it with the workspace fallback', async () => {
  const fixture = mountFocus()
  fixture.origin.focus(); fixture.origin.click(); await nextTick()
  expect(document.activeElement).toBe(fixture.heading)
  fixture.heading.remove(); fixture.open.value = false; await nextTick(); await nextTick()
  expect(document.activeElement).toBe(fixture.origin)
  expect(fixture.getFallback).not.toHaveBeenCalled()
})

const unusable: [string, (origin: HTMLButtonElement) => void][] = [
  ['removed', origin => origin.remove()],
  ['disabled', origin => { origin.disabled = true }],
  ['hidden ancestor', origin => { origin.parentElement!.style.display = 'none' }],
  ['hidden visibility', origin => { origin.style.visibility = 'hidden' }],
  ['hidden attribute', origin => { origin.hidden = true }],
  ['inert ancestor', origin => { origin.parentElement!.setAttribute('inert', '') }],
  ['ARIA-hidden ancestor', origin => { origin.parentElement!.setAttribute('aria-hidden', 'true') }],
  ['ARIA-disabled', origin => { origin.setAttribute('aria-disabled', 'true') }],
  ['focus not accepted', origin => { vi.spyOn(origin, 'focus').mockImplementation(() => {}) }],
]
it.each(unusable)('uses the stable workspace fallback when the origin is %s', async (_reason, makeUnusable) => {
  const fixture = mountFocus()
  fixture.origin.focus(); fixture.origin.click(); await nextTick()
  expect(document.activeElement).toBe(fixture.heading)
  makeUnusable(fixture.origin)
  fixture.heading.remove(); fixture.open.value = false; await nextTick(); await nextTick()
  expect(document.activeElement).toBe(fixture.fallback)
  expect(fixture.getFallback).toHaveBeenCalledTimes(1)
  expect(fixture.fallback.isConnected).toBe(true); expect(fixture.fallback.disabled).toBe(false)
})

it.each(['new', 'edit', 'removed-edit'] as const)('waits for native v-show reveal before restoring the %s workspace target', async mode => {
  host = document.createElement('div'); document.body.append(host)
  const open = ref(false), rowExists = ref(true)
  const workspace = ref<HTMLElement>(), origin = ref<HTMLButtonElement>(), fallback = ref<HTMLButtonElement>()
  app = createApp(defineComponent({ setup() {
    const focus = useInlineEditorFocus(open, () => fallback.value)
    const enter = (event: Event) => { open.value = true; void focus.enter(event) }
    return () => h('div', [
      withDirectives(h('section', { ref: workspace }, [
        h('button', { ref: fallback, onClick: enter }, 'New object'),
        rowExists.value ? h('button', { ref: origin, onClick: enter }, 'Edit object') : null,
      ]), [[vShow, !open.value]]),
      open.value ? h('div', [h('h2', { ref: focus.heading, tabindex: -1 }, 'Editing object'), h('button', { onClick: () => { open.value = false } }, 'Back')]) : null,
    ])
  } }))
  app.mount(host)
  const openingButton = mode === 'new' ? fallback.value! : origin.value!
  openingButton.focus(); openingButton.click(); await nextTick()
  expect(document.activeElement).toBe(host.querySelector('h2'))
  expect(workspace.value!.style.display).toBe('none')
  if (mode === 'removed-edit') { rowExists.value = false; await nextTick(); expect(openingButton.isConnected).toBe(false) }
  const target = mode === 'removed-edit' ? fallback.value! : openingButton
  const displaysAtFocus: string[] = []
  target.addEventListener('focus', () => displaysAtFocus.push(getComputedStyle(workspace.value!).display))
  const back = [...host.querySelectorAll('button')].find(button => button.textContent === 'Back')!
  back.focus(); back.click(); await nextTick(); await nextTick()
  expect(workspace.value!.style.display).not.toBe('none')
  expect(document.activeElement).toBe(target)
  expect(target.isConnected).toBe(true); expect(target.disabled).toBe(false)
  expect(displaysAtFocus).toHaveLength(1); expect(displaysAtFocus[0]).not.toBe('none')
})

it.each(['reopen', 'unmount'] as const)('cancels queued close restoration on %s', async action => {
  const fixture = mountFocus()
  fixture.origin.click(); await nextTick()
  const returnFocus = vi.spyOn(fixture.origin, 'focus')
  fixture.open.value = false
  await nextTick() // close watcher has yielded, but its full-flush continuation is pending
  if (action === 'reopen') fixture.open.value = true
  else { app!.unmount(); app = undefined }
  await nextTick(); await nextTick()
  expect(returnFocus).not.toHaveBeenCalled()
  expect(fixture.getFallback).not.toHaveBeenCalled()
})
