import { createApp, defineComponent, h, nextTick, type Component } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { VueQueryPlugin } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { createQueryClient } from '../../shared/query/client'
import { servicesKey } from '../../shared/services'
import { createAppI18n } from '../../shared/i18n'
import { en as baseEn, zh as baseZh } from '../../shared/i18n/messages'
import { en as groupEn, zh as groupZh } from './messages'
import { en as ruleEn, zh as ruleZh } from '../rules/messages'

export const json = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status, headers: { 'Content-Type': 'application/json' } })
export const failure = (status: number, code = 'test_failure') => new Response(JSON.stringify({ error: { code } }), { status })
export interface TestRequest { path: string; method: string; body: unknown; signal?: AbortSignal | null }
export type Handler = (request: TestRequest) => Response | Promise<Response>
/** Real services/transport/query/i18n/router, with only the HTTP boundary synthetic. */
export async function mountRouting(component: Component, handler: Handler) {
  sessionStorage.clear()
  const requests: TestRequest[] = []
  const session = createSession(async (input, init) => {
    const path = new URL(String(input), 'https://csp.invalid').pathname
    const request: TestRequest = { path, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined, signal: init?.signal }
    requests.push(request)
    if (path === '/api/v1/auth/status') return json({ mode: 'open', authenticated: true, subject: '' })
    return handler(request)
  })
  await session.probe()
  const queryClient = createQueryClient()
  // A deterministic test boundary, not a replacement query or mutation engine.
  queryClient.setDefaultOptions({ ...queryClient.getDefaultOptions(), queries: { ...queryClient.getDefaultOptions().queries, retry: false } })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component, meta: { titleKey: 'nav.rules' } }] })
  await router.push('/')
  await router.isReady()
  const i18n = createAppI18n('en-US', { en: { ...baseEn, groupDesk: groupEn, ruleDesk: ruleEn }, zh: { ...baseZh, groupDesk: groupZh, ruleDesk: ruleZh } })
  const app = createApp({ render: () => h(RouterView) })
  app.use(router); app.use(i18n); app.use(VueQueryPlugin, { queryClient })
  app.provide(servicesKey, { api: session.api, session, queryClient })
  const host = document.createElement('div'); document.body.append(host); app.mount(host)
  return { host, requests, session, queryClient, i18n, dispose() { app.unmount(); session.dispose(); queryClient.clear(); host.remove() } }
}
export async function mountSetup<T>(setup: () => T, handler: Handler) {
  let value!: T
  const mounted = await mountRouting(defineComponent({ setup() { value = setup(); return () => h('div') } }), handler)
  return { ...mounted, value }
}
export async function flushRouting() { for (let i = 0; i < 15; i++) await Promise.resolve(); await nextTick(); await new Promise(resolve => setTimeout(resolve, 0)); await nextTick() }
export function button(root: ParentNode, text: string): HTMLButtonElement {
  const found = [...root.querySelectorAll('button')].find(item => item.textContent?.trim() === text)
  if (!found) throw new Error(`Button not found: ${text}`)
  return found
}
export function inputValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) { input.value = value; input.dispatchEvent(new Event('input', { bubbles: true })) }
export function deferred<T>() { let resolve!: (value: T) => void; let reject!: (error: unknown) => void; const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no }); return { promise, resolve, reject } }
