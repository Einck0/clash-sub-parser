// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createRouter, createMemoryHistory, RouterView } from 'vue-router'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { ApiError, type Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn,zh as baseZh } from '../../shared/i18n/messages'
import { en,zh } from './messages'
import SourcesPage from './SourcesPage.vue'
async function settle() { for (let index = 0; index < 30; index++) await Promise.resolve(); await nextTick() }
describe('source page owns editor discard state', () => {
  let app: App; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup(); vi.restoreAllMocks() })
  it('guards recovered newer entry input after an unknown POST without replaying it', async () => {
    let rejectPost!: (error: unknown) => void; const response = new Promise<never>((_resolve,reject) => { rejectPost = reject }); let persisted = false
    const source = { id: 'b',name: 'Synthetic source',revision: 'r1',enabled: true,is_primary: false,refresh_policy: {},config: {},node_count: 1,source_node_count: 1 }
    const get = vi.fn(async (path: string) => path.endsWith('/entries') ? { items: [{ entry_id: 'b-0',subscription_id: 'b',payload_id: 'payload',ordinal: 0,name: 'Synthetic entry',entry_kind: 'notice',effective_kind: persisted ? 'proxy' : 'notice',user_kind_override: persisted ? 'proxy' : null,override_reason: persisted ? 'submitted' : '' }] } : { items: [source],total: 1,page: 1,page_size: 20 })
    const post = vi.fn(() => { persisted = true; return response })
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    const router = createRouter({ history: createMemoryHistory(),routes: [{ path: '/sources',component: SourcesPage,meta: { titleKey: 'nav.sources' } },{ path: '/other',component: { render: () => h('p','Other workspace') } }] }); await router.push('/sources'); await router.isReady()
    app = createApp({ render: () => h(RouterView) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,put: vi.fn(),patch: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(router); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const entries = [...host.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Source entries')!; entries.click(); await settle(); await vi.waitFor(() => expect(document.querySelector('.entries-desk article')).not.toBeNull())
    const kind = document.querySelector<HTMLSelectElement>('.entries-desk article select')!; const reason = document.querySelector<HTMLInputElement>('.entries-desk article input')!
    kind.value = 'proxy'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'submitted'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    const apply = [...document.querySelectorAll<HTMLButtonElement>('.entries-desk article button')].find(button => button.textContent?.trim() === 'Apply classification')!; apply.click(); await settle()
    kind.value = ''; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = ''; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle(); rejectPost(new ApiError(0,'network_error')); await settle()
    const reload = [...document.querySelectorAll<HTMLButtonElement>('.entries-desk footer button')].find(button => button.textContent?.trim() === 'Read server state')!; reload.click(); await settle()
    expect(post).toHaveBeenCalledTimes(1); expect(kind.value).toBe(''); expect(reason.value).toBe('')
    const dirty = new Event('beforeunload',{ cancelable: true }); window.dispatchEvent(dirty); expect(dirty.defaultPrevented).toBe(true)
    const confirm = vi.spyOn(window,'confirm').mockReturnValue(false); const close = document.querySelector<HTMLButtonElement>('[role="dialog"] button[aria-label="Close"]')!; close.click(); await settle()
    expect(confirm).toHaveBeenCalled(); expect(document.querySelector('.entries-desk')).not.toBeNull(); await router.push('/other'); await settle(); expect(router.currentRoute.value.path).toBe('/sources')
    confirm.mockReturnValue(true); close.click(); await settle(); await vi.waitFor(() => expect(document.querySelector('.entries-desk')).toBeNull())
    const discarded = new Event('beforeunload',{ cancelable: true }); window.dispatchEvent(discarded); expect(discarded.defaultPrevented).toBe(false); expect(post).toHaveBeenCalledTimes(1)
  })
  it('keeps the draft guard when close is cancelled and clears it after accepted discard', async () => {
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    const router = createRouter({ history: createMemoryHistory(),routes: [{ path: '/sources',component: SourcesPage,meta: { titleKey: 'nav.sources' } },{ path: '/other',component: { render: () => h('p','Other workspace') } }] }); await router.push('/sources'); await router.isReady()
    app = createApp({ render: () => h(RouterView) }); app.provide(servicesKey,{ session,queryClient,api: { get: vi.fn(async () => ({ items: [],total: 0,page: 1,page_size: 20 })),post: vi.fn(),put: vi.fn(),patch: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(router); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const add = [...host.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Add source')!; add.click(); await settle()
    await vi.waitFor(() => expect(document.querySelector('.source-editor')).not.toBeNull())
    const name = document.querySelector('.source-editor input')! as HTMLInputElement; name.value = 'Unsaved synthetic source'; name.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    const before = new Event('beforeunload',{ cancelable: true }); window.dispatchEvent(before); expect(before.defaultPrevented).toBe(true)
    const confirm = vi.spyOn(window,'confirm').mockReturnValue(false)
    const close = document.querySelector('[role="dialog"] button[aria-label="Close"]')! as HTMLButtonElement
    close.click(); await settle(); expect(document.querySelector('.source-editor')).not.toBeNull(); expect(name.value).toBe('Unsaved synthetic source')
    const stillDirty = new Event('beforeunload',{ cancelable: true }); window.dispatchEvent(stillDirty); expect(stillDirty.defaultPrevented).toBe(true)
    confirm.mockReturnValue(true); close.click(); await settle(); await vi.waitFor(() => expect(document.querySelector('.source-editor')).toBeNull())
    const discarded = new Event('beforeunload',{ cancelable: true }); window.dispatchEvent(discarded); expect(discarded.defaultPrevented).toBe(false)
    confirm.mockClear(); await router.push('/other'); await settle(); expect(router.currentRoute.value.path).toBe('/other'); expect(confirm).not.toHaveBeenCalled()
  })
})
