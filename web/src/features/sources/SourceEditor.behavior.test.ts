// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { QueryClient } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { ApiError, type Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn, zh as baseZh } from '../../shared/i18n/messages'
import { en, zh } from './messages'
import SourceEditor from './SourceEditor.vue'
import { emptySource, sourceRecord, type Source } from './model'
const fixture = () => sourceRecord({ ...emptySource(),id: 'source-a',revision: 'rev-a',name: 'Saved source',is_primary: false,node_count: 0,source_node_count: 0 })
async function settle() { for (let index = 0; index < 12; index++) await Promise.resolve(); await nextTick() }
describe('formal source editor', () => {
  let app: App | undefined; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup(); vi.restoreAllMocks() })
  async function mount(source: Source | null, get: ReturnType<typeof vi.fn> = vi.fn(async () => fixture()), post: ReturnType<typeof vi.fn> = vi.fn(async () => fixture()), patch: ReturnType<typeof vi.fn> = vi.fn(async () => fixture())) {
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe()
    const queryClient = new QueryClient(); cleanup = () => { session.dispose(); queryClient.clear() }
    const saved = vi.fn(); app = createApp({ render: () => h(SourceEditor,{ source,onSaved: saved }) })
    app.provide(servicesKey,{ session,queryClient,api: { get,post,patch,put: vi.fn(),delete: vi.fn() } as unknown as Api })
    app.use(createAppI18n('en-US',{ en: { ...baseEn,sourceEditor: en },zh: { ...baseZh,sourceEditor: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    return { saved,get,post,patch }
  }
  function input(label: string,value: string) { const field = [...host.querySelectorAll('label')].find(item => item.textContent?.startsWith(label))!.querySelector('input')!; field.value = value; field.dispatchEvent(new Event('input',{ bubbles: true })); return field }
  function button(label: string) { return [...host.querySelectorAll('button')].find(item => item.textContent?.trim() === label)! }
  it('suggests a URL name only until the user edits it and preserves input after a 409', async () => {
    const patch = vi.fn(async () => { throw new ApiError(409,'revision_conflict') })
    await mount(null)
    input('Source URL','https://one.example.test/sub'); await settle()
    expect((host.querySelector('input') as HTMLInputElement).value).toBe('example')
    input('Name','Human name'); input('Source URL','https://another.different.test/sub'); await settle()
    expect((host.querySelector('input') as HTMLInputElement).value).toBe('Human name')
    app!.unmount(); host.remove(); cleanup()
    await mount(fixture(),undefined,undefined,patch); input('Name','My unsaved name')
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await settle()
    expect(host.textContent).toContain('changed elsewhere'); expect((host.querySelector('input') as HTMLInputElement).value).toBe('My unsaved name')
    expect(patch).toHaveBeenCalledWith('/api/v1/subscriptions/source-a',expect.not.objectContaining({ source_url_secret_ref: expect.anything() }),{ headers: { 'If-Match': 'rev-a' } })
  })
  it('reports accepted-but-unconfirmed without recreating the source, then only retries GET', async () => {
    const get = vi.fn().mockRejectedValueOnce(new ApiError(0,'network_error')).mockResolvedValueOnce(fixture())
    const { post,saved } = await mount(null,get)
    input('Name','Synthetic new source'); input('Source URL','https://fixture.invalid/sub')
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await settle()
    expect(host.textContent).toContain('Change accepted'); expect(saved).not.toHaveBeenCalled()
    expect(button('Save changes').disabled).toBe(true)
    button('Read server state').click(); await settle()
    expect(post).toHaveBeenCalledTimes(1); expect(get).toHaveBeenCalledTimes(2); expect(saved).toHaveBeenCalledTimes(1)
  })
})
