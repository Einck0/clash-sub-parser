// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, defineComponent, h, reactive, type App } from 'vue'
import { useDraft } from './useDraft'
import { servicesKey } from '../services'
import { createSession } from '../../features/auth/session'
import { createQueryClient } from '../query/client'

describe('draft isolation entry point', () => {
  let app: App | undefined
  afterEach(() => app?.unmount())
  it('copies confirmed values, ignores external refreshes, and clears private drafts on session change', async () => {
    sessionStorage.clear()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open', authenticated: true, subject: '' } })))
    const queryClient = createQueryClient()
    let draft!: ReturnType<typeof useDraft<{ name: string }>>
    app = createApp(defineComponent({ setup() { draft = useDraft({ name: '' }); return () => h('span', draft.value.value.name) } }))
    app.provide(servicesKey, { session, api: session.api, queryClient })
    const host = document.createElement('div'); app.mount(host)
    const canonical = reactive({ name: 'Synthetic saved name' })
    draft.reset(canonical)
    canonical.name = 'Different background result'
    expect(draft.value.value.name).toBe('Synthetic saved name')
    draft.update({ name: 'Unsubmitted edit' })
    expect(draft.dirty.value).toBe(true)
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0)
    await session.probe()
    expect(draft.value.value.name).toBe('')
    expect(draft.dirty.value).toBe(false)
    session.dispose(); queryClient.clear()
  })
})
