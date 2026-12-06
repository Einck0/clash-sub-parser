// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, defineComponent, h, nextTick, reactive, type App } from 'vue'
import QueryState from './QueryState.vue'
import { createAppI18n } from '../i18n'

describe('shared confirmation and content states', () => {
  let app: App | undefined
  let host: HTMLDivElement | undefined
  afterEach(() => { app?.unmount(); host?.remove() })
  it('separates loading, known data, background read and failed confirmation without replacing facts', async () => {
    const state = reactive({ pending: true, fetching: true, error: undefined as unknown, hasData: false, empty: false })
    let retries = 0
    app = createApp(defineComponent({ setup: () => () => h(QueryState, { ...state, onRetry: () => retries++ }, { default: () => h('span', { id: 'confirmed-fact' }, 'Synthetic confirmed result') }) }))
    app.use(createAppI18n('en-US'))
    host = document.createElement('div'); document.body.append(host); app.mount(host)
    expect(host.textContent).toContain('Loading confirmed data')
    expect(host.querySelector('#confirmed-fact')).toBeNull()
    Object.assign(state, { pending: false, fetching: false, hasData: true }); await nextTick()
    const fact = host.querySelector('#confirmed-fact')!
    state.fetching = true; await nextTick()
    expect(host.querySelector('#confirmed-fact')).toBe(fact)
    expect(host.textContent).toContain('Checking for updates')
    state.fetching = false; state.error = new Error('Synthetic failure'); await nextTick()
    expect(host.querySelector('#confirmed-fact')).toBe(fact)
    expect(host.textContent).toContain('Showing last confirmed data')
    host.querySelector('button')!.click(); expect(retries).toBe(1)
    state.error = undefined; state.empty = true; await nextTick()
    expect(host.textContent).toContain('No records yet')
    expect(host.querySelector('#confirmed-fact')).toBeNull()
  })
})
