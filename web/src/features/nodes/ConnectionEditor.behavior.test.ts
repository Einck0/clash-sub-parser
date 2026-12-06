// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { QueryClient } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { servicesKey } from '../../shared/services'
import { ApiError, createApi, type Api } from '../../shared/api/transport'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn,zh as baseZh } from '../../shared/i18n/messages'
import { en,zh } from './messages'
import ConnectionEditor from './ConnectionEditor.vue'
import { nodeRecord } from './inventoryModel'
describe('formal connection editor', () => {
  let app: App; let host: HTMLDivElement; let cleanup = () => {}
  afterEach(() => { app?.unmount(); host?.remove(); cleanup() })
  it('mounts real Go base64 reserved data, preserves it on unrelated edits and round-trips explicit edits', async () => {
    const wire = { logical_id: 'wireguard-a',display_name: 'Synthetic WireGuard',protocol: 'wireguard',active: true,server: 'fixture.invalid',port: 51820,credentials: { local_address: ['10.0.0.2/32'],private_key: 'synthetic',public_key: 'synthetic-public',reserved: 'AQID' as string | undefined } }
    const patches: Record<string,unknown>[] = []; let reads = 0
    const api = createApi({ credentials: () => ({ epoch: 0,bearer: null,csrf: null }),onUnauthorized: () => {},fetcher: async (_url,init) => {
      if (init?.method === 'PATCH') { const patch = JSON.parse(String(init.body)); patches.push(patch); if (patch.server !== undefined) wire.server = patch.server; if (patch.reserved !== undefined) wire.credentials.reserved = patch.reserved || undefined }
      else reads++
      return new Response(JSON.stringify({ data: { node: wire } }))
    } })
    const current = ref(nodeRecord(JSON.parse(JSON.stringify(wire)))); const editorKey = ref(0); const dirty = vi.fn()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient(); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(ConnectionEditor,{ key: editorKey.value,node: current.value,confirmed: true,onDirty: dirty,onSaved: node => { current.value = node; editorKey.value++ } }) }); app.provide(servicesKey,{ session,queryClient,api }); app.use(createAppI18n('en-US',{ en: { ...baseEn,nodeDesk: en },zh: { ...baseZh,nodeDesk: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await nextTick()
    const field = (label: string) => [...host.querySelectorAll('label')].find(item => item.textContent?.startsWith(label))!.querySelector('input')!
    // A PATCH receipt is not confirmation; wait for canonical GET and the new editable instance.
    const confirmed = async (count: number) => vi.waitFor(() => {
      expect(editorKey.value).toBe(count); expect(reads).toBe(count); expect(patches).toHaveLength(count)
      expect(host.querySelector('fieldset')!.disabled).toBe(false); expect(dirty).toHaveBeenLastCalledWith(false)
    })
    expect(field('Reserved bytes').value).toBe('1,2,3')
    field('Server').value = 'new.invalid'; field('Server').dispatchEvent(new Event('input',{ bubbles: true })); await nextTick(); expect(dirty).toHaveBeenLastCalledWith(true)
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await confirmed(1)
    expect(patches[0]).toEqual({ server: 'new.invalid' }); expect(current.value.server).toBe('new.invalid'); expect(wire.credentials.reserved).toBe('AQID'); expect(field('Reserved bytes').value).toBe('1,2,3')
    field('Reserved bytes').value = '4,5,6'; field('Reserved bytes').dispatchEvent(new Event('input',{ bubbles: true })); await nextTick(); expect(dirty).toHaveBeenLastCalledWith(true)
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await confirmed(2)
    expect(patches[1]).toEqual({ reserved: 'BAUG' }); expect(current.value.credentials?.reserved).toEqual([4,5,6]); expect(field('Reserved bytes').value).toBe('4,5,6'); expect(reads).toBe(2)
    for (const invalid of ['256,0,0','1,,3','0x1,2,3','1.5,2,3','1,2']) {
      field('Reserved bytes').value = invalid; field('Reserved bytes').dispatchEvent(new Event('input',{ bubbles: true })); await nextTick(); host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await nextTick()
      expect(patches).toHaveLength(2); expect(host.textContent).toContain('integer bytes (0–255)')
    }
    field('Reserved bytes').value = ''; field('Reserved bytes').dispatchEvent(new Event('input',{ bubbles: true })); await nextTick(); host.querySelector('form')!.dispatchEvent(new Event('submit',{ bubbles: true,cancelable: true })); await confirmed(3)
    expect(patches[2]).toEqual({ reserved: '' }); expect(current.value.credentials?.reserved).toBeUndefined(); expect(field('Reserved bytes').value).toBe(''); expect(reads).toBe(3)
  })
  it('retains hidden protocol fields, sends only edits and blocks writes after detail confirmation fails', async () => {
    const node = nodeRecord({ logical_id: 'node-a',display_name: 'Synthetic TUIC',protocol: 'tuic',active: true,server: 'fixture.invalid',port: 443,credentials: { uuid: 'synthetic-id',password: 'synthetic-secret',congestion_control: 'bbr',transport: { preserved: 'yes' } } })
    const confirmed = ref(true); const patch = vi.fn(async () => ({})); const get = vi.fn().mockRejectedValueOnce(new ApiError(0,'network_error')).mockResolvedValueOnce({ node: { ...node,server: 'new.invalid' } }); const saved = vi.fn()
    const session = createSession(async () => new Response(JSON.stringify({ data: { mode: 'open',authenticated: true,subject: '' } }))); await session.probe(); const queryClient = new QueryClient(); cleanup = () => { session.dispose(); queryClient.clear() }
    app = createApp({ render: () => h(ConnectionEditor,{ node,confirmed: confirmed.value,onSaved: saved }) }); app.provide(servicesKey,{ session,queryClient,api: { get,patch,post: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }); app.use(createAppI18n('en-US',{ en: { ...baseEn,nodeDesk: en },zh: { ...baseZh,nodeDesk: zh } }))
    host = document.createElement('div'); document.body.append(host); app.mount(host); await nextTick()
    const server = [...host.querySelectorAll('label')].find(label => label.textContent === 'Server')!.querySelector('input')!; server.value = 'new.invalid'; server.dispatchEvent(new Event('input',{ bubbles: true })); await nextTick()
    confirmed.value = false; await nextTick(); expect(host.querySelector('fieldset')!.disabled).toBe(true)
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ cancelable: true,bubbles: true })); await nextTick(); expect(patch).not.toHaveBeenCalled()
    confirmed.value = true; await nextTick(); host.querySelector('form')!.dispatchEvent(new Event('submit',{ cancelable: true,bubbles: true }))
    await vi.waitFor(() => { expect(host.textContent).toContain('Change accepted'); expect(get).toHaveBeenCalledTimes(1) })
    expect(patch).toHaveBeenCalledWith('/api/v1/nodes/node-a/connection',{ server: 'new.invalid' }); expect(saved).not.toHaveBeenCalled()
    // An accepted write with failed readback can only retry GET, never replay PATCH.
    expect(host.querySelector('fieldset')!.disabled).toBe(true)
    host.querySelector('form')!.dispatchEvent(new Event('submit',{ cancelable: true,bubbles: true })); await nextTick(); expect(patch).toHaveBeenCalledTimes(1)
    const reload = [...host.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Re-read saved facts')!; reload.click()
    await vi.waitFor(() => { expect(saved).toHaveBeenCalledTimes(1); expect(host.textContent).toContain(en.confirmed) })
    expect(get).toHaveBeenCalledTimes(2); expect(patch).toHaveBeenCalledTimes(1)
  })
})
