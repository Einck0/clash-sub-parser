// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { ApiError, type Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn,zh as baseZh } from '../../shared/i18n/messages'
import { en,zh } from './messages'
import SourceEntries from './SourceEntries.vue'
async function settle() { for (let index = 0; index < 30; index++) await Promise.resolve(); await nextTick() }
function deferred<T>() { let resolve!: (value: T) => void; let reject!: (error: unknown) => void; const promise = new Promise<T>((done,fail) => { resolve = done; reject = fail }); return { promise,resolve,reject } }
const entry = (source: string,ordinal = 0) => ({ entry_id: `${source}-${ordinal}`,subscription_id: source,payload_id: `${source}-payload`,ordinal,name: `Synthetic ${source} ${ordinal}`,entry_kind: 'notice',effective_kind: 'notice',user_kind_override: null })
describe('new source entry consumer', () => {
  let app: App; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup() })
  it('retains newer kind/reason edits made during deferred POST and canonical GET', async () => {
    const postDone = deferred<unknown>(); const readDone = deferred<unknown>(); let reads = 0
    const get = vi.fn(async () => ++reads === 1 ? { items: [entry('b')],total: 1 } : readDone.promise)
    const post = vi.fn(() => postDone.promise); const dirty = vi.fn()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(SourceEntries,{ sourceID: 'b',onDirty: dirty }) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const kind = host.querySelector('article select')! as HTMLSelectElement; const reason = host.querySelector('article input')! as HTMLInputElement
    kind.value = 'proxy'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'submitted reason'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    const apply = [...host.querySelectorAll<HTMLButtonElement>('article button')].find(button => button.textContent?.trim() === 'Apply classification')!; apply.click(); await settle()
    expect(apply.disabled).toBe(true)
    reason.value = 'typed during POST'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    postDone.resolve({}); await settle(); expect(reads).toBe(2)
    kind.value = 'unknown'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'typed during GET'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    readDone.resolve({ items: [{ ...entry('b'),effective_kind: 'proxy',user_kind_override: 'proxy',override_reason: 'submitted reason' }],total: 1 }); await settle()
    expect(post).toHaveBeenCalledWith('/api/v1/subscriptions/b/entries/b-0/override',{ user_kind_override: 'proxy',reason: 'submitted reason' })
    expect(reason.value).toBe('typed during GET'); expect(kind.value).toBe('unknown'); expect(dirty).toHaveBeenLastCalledWith(true); expect(host.textContent).toContain('Your newer input is still unsaved'); expect(apply.disabled).toBe(false)
    kind.value = 'proxy'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'submitted reason'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    expect(dirty).toHaveBeenLastCalledWith(false)
  })
  it('retains newer restore drafts across failed canonical reads and retries only GET', async () => {
    const postDone = deferred<unknown>(); const readDone = deferred<unknown>(); let reads = 0
    const get = vi.fn(async () => ++reads === 1 ? { items: [{ ...entry('b'),effective_kind: 'proxy',user_kind_override: 'proxy',override_reason: 'saved reason' }] } : reads === 2 ? readDone.promise : { items: [entry('b')] })
    const post = vi.fn(() => postDone.promise); const dirty = vi.fn()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(SourceEntries,{ sourceID: 'b',onDirty: dirty }) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const restore = [...host.querySelectorAll<HTMLButtonElement>('article button')].find(button => button.textContent?.trim() === 'Restore automatic')!; restore.click(); await settle()
    const kind = host.querySelector('article select')! as HTMLSelectElement; const reason = host.querySelector('article input')! as HTMLInputElement
    kind.value = 'unknown'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'newer restore draft'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    postDone.resolve({}); await settle(); readDone.resolve({ malformed: true }); await settle()
    expect(post).toHaveBeenCalledWith('/api/v1/subscriptions/b/entries/b-0/override',{ user_kind_override: null,reason: 'saved reason' }); expect(reads).toBe(2)
    expect(reason.value).toBe('newer restore draft'); expect(dirty).toHaveBeenLastCalledWith(true)
    const reload = [...host.querySelectorAll<HTMLButtonElement>('footer button')].find(button => button.textContent?.trim() === 'Read server state')!; reload.click(); await settle()
    expect(reads).toBe(3); expect(post).toHaveBeenCalledTimes(1); expect(kind.value).toBe('unknown'); expect(reason.value).toBe('newer restore draft'); expect(host.textContent).toContain('Your newer input is still unsaved')
    kind.value = ''; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = ''; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle(); expect(dirty).toHaveBeenLastCalledWith(false)
  })
  it.each([
    { name: 'unknown response after persistence with newer original input',status: 0,saved: 'submitted',editBack: true,dirtyAfter: true },
    { name: 'unknown response without persistence with submitted input',status: 0,saved: 'original',editBack: false,dirtyAfter: true },
    { name: 'unknown response without persistence with newer original input',status: 0,saved: 'original',editBack: true,dirtyAfter: false },
    { name: 'conflict response with changed canonical facts and newer input',status: 409,saved: 'other',editBack: true,dirtyAfter: true },
  ])('reconciles $name with GET only and compares against recovered facts', async ({ status,saved,editBack,dirtyAfter }) => {
    const postDone = deferred<unknown>(); const readDone = deferred<unknown>(); let reads = 0; let persisted: Record<string,unknown> | undefined
    const get = vi.fn(async () => ++reads === 1 ? { items: [entry('b')] } : readDone.promise)
    const post = vi.fn((_path: string,body: Record<string,unknown>) => { if (saved === 'submitted') persisted = { ...body }; return postDone.promise }); const dirty = vi.fn()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(SourceEntries,{ sourceID: 'b',onDirty: dirty }) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const kind = host.querySelector('article select')! as HTMLSelectElement; const reason = host.querySelector('article input')! as HTMLInputElement
    kind.value = 'proxy'; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = 'submitted'; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle()
    const apply = [...host.querySelectorAll<HTMLButtonElement>('article button')].find(button => button.textContent?.trim() === 'Apply classification')!; apply.click(); await settle()
    if (editBack) { kind.value = ''; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = ''; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle(); expect(dirty).toHaveBeenLastCalledWith(false) }
    postDone.reject(new ApiError(status,status === 409 ? 'conflict' : 'network_error')); await settle(); expect(apply.disabled).toBe(true)
    const reload = [...host.querySelectorAll<HTMLButtonElement>('footer button')].find(button => button.textContent?.trim() === 'Read server state')!; reload.click(); await settle()
    const canonicalKind = persisted ? 'proxy' : saved === 'other' ? 'unknown' : ''; const canonicalReason = persisted ? 'submitted' : saved === 'other' ? 'external change' : ''
    readDone.resolve({ items: [{ ...entry('b'),effective_kind: canonicalKind || 'notice',user_kind_override: canonicalKind || null,override_reason: canonicalReason }] }); await settle()
    expect(get).toHaveBeenCalledTimes(2); expect(post).toHaveBeenCalledTimes(1); expect(post).toHaveBeenCalledWith('/api/v1/subscriptions/b/entries/b-0/override',{ user_kind_override: 'proxy',reason: 'submitted' })
    expect(kind.value).toBe(editBack ? '' : 'proxy'); expect(reason.value).toBe(editBack ? '' : 'submitted'); expect(dirty).toHaveBeenLastCalledWith(dirtyAfter); expect(apply.disabled).toBe(false); expect(host.textContent).not.toContain('Change accepted')
    kind.value = canonicalKind; kind.dispatchEvent(new Event('change',{ bubbles: true })); reason.value = canonicalReason; reason.dispatchEvent(new Event('input',{ bubbles: true })); await settle(); expect(dirty).toHaveBeenLastCalledWith(false)
  })
  it('rejects late source responses, pages real entries, and submits overrides with canonical readback', async () => {
    const old = deferred<unknown>(); let override = false
    const get = vi.fn(async (path: string) => path.includes('/a/') ? old.promise : { items: Array.from({ length: 21 },(_,index) => ({ ...entry('b',index),...(override && index === 0 ? { effective_kind: 'proxy',user_kind_override: 'proxy' } : {}) })),total: 21 })
    const post = vi.fn(async () => { override = true; return {} }); const sourceID = ref('a')
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(SourceEntries,{ sourceID: sourceID.value }) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle(); sourceID.value = 'b'; await settle()
    old.resolve({ items: [entry('a')],total: 1 }); await settle()
    expect(host.textContent).not.toContain('Synthetic a'); expect(host.querySelectorAll('article')).toHaveLength(20)
    const select = host.querySelector('article select')! as HTMLSelectElement; select.value = 'proxy'; select.dispatchEvent(new Event('change',{ bubbles: true })); await settle()
    const apply = [...host.querySelectorAll<HTMLButtonElement>('article button')].find(button => button.textContent?.trim() === 'Apply classification')!; apply.click(); await settle()
    expect(post).toHaveBeenCalledWith('/api/v1/subscriptions/b/entries/b-0/override',{ user_kind_override: 'proxy',reason: '' })
    expect(host.querySelector('article')!.textContent).toContain('Restore automatic')
    const next = [...host.querySelectorAll<HTMLButtonElement>('footer button')].find(button => button.textContent?.trim() === 'Next')!; next.click(); await settle(); expect(host.querySelectorAll('article')).toHaveLength(1); expect(host.textContent).toContain('Synthetic b 20')
  })
})
