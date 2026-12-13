// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import SectionState from './SectionState.vue'

describe('SectionState retained content', () => {
  let app: ReturnType<typeof createApp> | undefined
  afterEach(() => { app?.unmount(); app = undefined; document.body.innerHTML = '' })

  it('keeps the same focused content through refresh, failure and retry', async () => {
    const state = reactive({ loaded: true, loading: false, error: '' })
    const host = document.createElement('div')
    document.body.append(host)
    app = createApp({ render: () => h(SectionState, state, { default: () => h('input', { value: 'retained draft' }) }) })
    app.mount(host)
    const input = host.querySelector('input')!
    input.focus()
    state.loading = true
    await nextTick()
    expect(host.querySelector('input')).toBe(input)
    expect(document.activeElement).toBe(input)
    expect(host.querySelector('[data-testid="section-loading"]')).toBeNull()
    expect(host.firstElementChild?.getAttribute('aria-busy')).toBe('true')
    state.loading = false
    state.error = 'Synthetic offline'
    await nextTick()
    expect(host.querySelector('input')).toBe(input)
    expect(host.querySelector('[role="alert"]')?.textContent).toContain('Synthetic offline')
    state.loading = true
    await nextTick()
    expect(host.querySelector('[role="alert"]')).not.toBeNull()
    expect(host.querySelector('button')?.disabled).toBe(true)
    expect(document.activeElement).toBe(input)
  })

  it('distinguishes loaded empty content from the initial request and initial failure', async () => {
    const state = reactive({ loaded: false, loading: true, error: '', empty: true })
    const host = document.createElement('div')
    document.body.append(host)
    app = createApp({ render: () => h(SectionState, state, { default: () => h('input') }) })
    app.mount(host)
    expect(host.querySelector('[data-testid="section-loading"]')).not.toBeNull()
    expect(host.querySelector('[data-testid="section-empty"]')).toBeNull()
    state.loading = false
    state.error = 'Synthetic unavailable'
    await nextTick()
    expect(host.querySelector('[data-testid="section-empty"]')).toBeNull()
    expect(host.querySelector('input')).toBeNull()
    state.error = ''
    state.loaded = true
    await nextTick()
    const empty = host.querySelector('[data-testid="section-empty"]')
    expect(empty).not.toBeNull()
    state.loading = true
    await nextTick()
    expect(host.querySelector('[data-testid="section-empty"]')).toBe(empty)
    expect(host.querySelector('[data-testid="section-loading"]')).toBeNull()
  })
})
