// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createAppI18n } from '../i18n'
import { useLeaveGuard } from './useLeaveGuard'

describe('explicit editor leave guard', () => {
  let app: ReturnType<typeof createApp> | undefined
  afterEach(() => { app?.unmount(); vi.restoreAllMocks() })
  it('guards dirty route changes and native unload but never a clean form; releases on unmount', async () => {
    const dirty = ref(false)
    const Editor = defineComponent({ setup() { useLeaveGuard(dirty); return () => h('input') } })
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/edit', component: Editor }, { path: '/other', component: { render: () => h('div') } }] })
    await router.push('/edit'); await router.isReady()
    app = createApp({ render: () => h(RouterView) }).use(router).use(createAppI18n('en-US'))
    app.mount(document.createElement('div')); await nextTick()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    dirty.value = true; await router.push('/other')
    expect(router.currentRoute.value.path).toBe('/edit'); expect(confirm).toHaveBeenCalledOnce()
    const blocked = new Event('beforeunload', { cancelable: true }); window.dispatchEvent(blocked); expect(blocked.defaultPrevented).toBe(true)
    dirty.value = false; await router.push('/other'); expect(router.currentRoute.value.path).toBe('/other'); expect(confirm).toHaveBeenCalledOnce()
    const released = new Event('beforeunload', { cancelable: true }); window.dispatchEvent(released); expect(released.defaultPrevented).toBe(false)
  })
})
