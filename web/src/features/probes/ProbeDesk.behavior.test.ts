// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import type { Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn,zh as baseZh } from '../../shared/i18n/messages'
import { en,zh } from './messages'
import ProbeDesk from './ProbeDesk.vue'
async function settle() { for (let index = 0; index < 30; index++) await Promise.resolve(); await nextTick() }
describe('probe desk action intent', () => {
  let app: App; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup() })
  it('sends saved kinds intact for selected/all and flags only the dedicated single speed action', async () => {
    const get = vi.fn(async (path: string) => path.endsWith('/schedule') ? { kinds: ['ai','speed'] } : path.endsWith('/pool') ? { tasks: [] } : { node: { logical_id: path.split('/').pop(),display_name: 'Synthetic',protocol: 'ss',active: true,probe_eligibility: { eligible: true,reason: 'eligible' } } })
    const post = vi.fn(async (_path: string,_body?: unknown) => ({ run_id: crypto.randomUUID(),state: 'queued' }))
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }); cleanup = () => { session.dispose(); queryClient.clear() }
    const desk = ref<InstanceType<typeof ProbeDesk> | null>(null)
    app = createApp({ render: () => h(ProbeDesk,{ ref: desk,selection: new Set(['a','b']),refreshFacts: async () => {} }) }); app.provide(servicesKey,{ session,queryClient,api: { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(VueQueryPlugin,{ queryClient }); app.use(createAppI18n('en-US',{ en: { ...baseEn,probeDesk: en },zh: { ...baseZh,probeDesk: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await settle()
    const start = () => [...host.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Start detection')!.click()
    start(); await settle(); expect(post.mock.calls[0]?.[1]).toMatchObject({ target: 'selected',node_logical_ids: ['a','b'],kinds: ['ai','speed'] }); expect(post.mock.calls[0]?.[1]).not.toHaveProperty('manual_speed')
    const scope = host.querySelector('select')!; scope.value = 'all'; scope.dispatchEvent(new Event('change',{ bubbles: true })); await settle(); start(); await settle()
    expect(post.mock.calls[1]?.[1]).toMatchObject({ target: 'all',node_logical_ids: [],kinds: ['ai','speed'] }); expect(post.mock.calls[1]?.[1]).not.toHaveProperty('manual_speed')
    await desk.value!.single('a','speed'); expect(post.mock.calls[2]?.[1]).toMatchObject({ target: 'selected',node_logical_ids: ['a'],kinds: ['speed'],manual_speed: true })
  })
})
