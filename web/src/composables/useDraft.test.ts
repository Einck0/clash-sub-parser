// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { router } from '@/router'
import { useDraft } from '@/draft'

describe('draft navigation guard', () => {
  let app: ReturnType<typeof createApp> | undefined
  afterEach(async () => {
    app?.unmount()
    app = undefined
    vi.restoreAllMocks()
    await router.push('/dashboard')
  })

  it('blocks a dirty path change until discard is explicitly confirmed', async () => {
    await router.push('/dashboard')
    const dirty = ref(false)
    const host = document.createElement('div')
    document.body.append(host)
    app = createApp({
      setup() {
        useDraft(() => dirty.value)
        return () => h('textarea', { value: 'draft' })
      },
    })
    app.mount(host)
    dirty.value = true
    await nextTick()
    vi.spyOn(window, 'confirm').mockReturnValue(false)
    await router.push('/settings')
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(window.confirm).toHaveBeenCalled()
    vi.mocked(window.confirm).mockReturnValue(true)
    await router.push('/settings')
    expect(router.currentRoute.value.path).toBe('/settings')
    host.remove()
  })

  it('removes its beforeunload listener after the draft scope is disposed', () => {
    const dirty = ref(true)
    const host = document.createElement('div')
    document.body.append(host)
    const remove = vi.spyOn(window, 'removeEventListener')
    app = createApp({ setup() { useDraft(() => dirty.value); return () => h('div') } })
    app.mount(host)
    app.unmount()
    app = undefined
    expect(remove).toHaveBeenCalledWith('beforeunload', expect.any(Function))
    host.remove()
  })
})
