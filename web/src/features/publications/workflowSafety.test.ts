// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import PublicationsView from './PublicationsView.vue'
import { clearPublicationCapabilities, usePublications } from './usePublications'
import type { PreviewResult } from './publicationTypes'

const result: PreviewResult = {
  target: 'mihomo', snapshot_id: 'snapshot-current', snapshot_digest: 'snapshot-digest',
  content_digest: 'content-digest', content: 'proxies: []', content_type: 'application/yaml', filename: 'mihomo.yaml',
  manifest: { node_count: 1, excluded_count: 2, excluded: [
    { node_id: 'node-legacy', display_name: 'Tokyo Legacy', reason: 'Unsupported transport' },
    { node_id: 'safe-node-id', reason: 'Missing required capability' },
  ] },
}

describe('Export workflow safety', () => {
  let app: ReturnType<typeof createApp> | null = null
  let container: HTMLDivElement
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
    setLocale('zh-CN')
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/settings/public-base-url'
      ? { public_base_url: '' } : { export_mode: 'open' })
    container = document.createElement('div')
    document.body.appendChild(container)
  })
  afterEach(() => {
    app?.unmount()
    app = null
    container.remove()
    localStorage.clear()
    sessionStorage.clear()
    vi.restoreAllMocks()
  })
  async function flush() {
    await Promise.resolve()
    await nextTick()
    await Promise.resolve()
    await nextTick()
  }

  it('mounts configuration only on explicit disclosure of the current preview', async () => {
    const content = 'proxies:\n  - name: synthetic-private-entry'
    vi.spyOn(api, 'post').mockResolvedValue({ ...result, content })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await flush()
    const button = (id: string) => container.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!
    const toggle = async () => {
      button('reveal-preview-content').click()
      await nextTick()
    }
    const expectConcealed = () => {
      expect(container.textContent).not.toContain(content)
      expect(container.querySelector('[data-testid="preview-content"]')).toBeNull()
      expect(button('reveal-preview-content').getAttribute('aria-expanded')).toBe('false')
    }
    button('export-snapshot-tab').click()
    await nextTick()
    button('generate-preview-btn').click()
    await flush()
    expectConcealed()
    await toggle()
    expect(button('reveal-preview-content').getAttribute('aria-expanded')).toBe('true')
    expect(container.querySelector('[data-testid="preview-content"]')?.textContent).toBe(content)
    await toggle()
    expectConcealed()
    await toggle()
    button('export-live-tab').click()
    await nextTick()
    expectConcealed()
    button('export-snapshot-tab').click()
    await nextTick()
    expectConcealed()
    await toggle()
    button('generate-preview-btn').click()
    await flush()
    expectConcealed()
    await toggle()
    window.dispatchEvent(new Event('blur'))
    await nextTick()
    expectConcealed()
    await toggle()
    const select = container.querySelector<HTMLSelectElement>('[data-testid="preview-target-select"]')!
    select.value = 'surge'
    select.dispatchEvent(new Event('change'))
    await nextTick()
    expect(container.textContent).not.toContain(content)
    expect(container.querySelector('[data-testid="reveal-preview-content"]')).toBeNull()
  })

  it('drops download and publish actions when the session ends with a preview open', async () => {
    vi.spyOn(api, 'post').mockResolvedValue(result)
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await flush()
    container.querySelector<HTMLButtonElement>('[data-testid="export-snapshot-tab"]')!.click()
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await flush()
    expect(container.querySelector('[data-testid="preview-actions"]')).not.toBeNull()
    container.querySelector<HTMLButtonElement>('[data-testid="reveal-preview-content"]')!.click()
    await nextTick()
    expect(container.textContent).toContain(result.content)
    clearPublicationCapabilities()
    await nextTick()
    expect(container.textContent).not.toContain(result.content)
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    expect(container.querySelector('[data-testid="preview-exclusions"]')).toBeNull()
  })

  it('keeps snapshot exclusions and failures separate from the real saved-data live link', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue(result)
    const fetch = vi.spyOn(globalThis, 'fetch')
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await flush()
    await vi.waitFor(() => expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')!.value).toBe(`${location.origin}/clash`))
    container.querySelector<HTMLButtonElement>('[data-testid="export-snapshot-tab"]')!.click()
    await nextTick()
    expect(container.querySelector<HTMLElement>('[data-testid="publication-preview-panel"]')!.style.display).not.toBe('none')
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await flush()
    expect(post).toHaveBeenCalledWith('/api/v1/publications/preview', { target: 'mihomo' })
    const exclusions = container.querySelector('[data-testid="preview-exclusions"]')!
    expect(exclusions.textContent).toContain('Tokyo Legacy')
    expect(exclusions.textContent).toContain('safe-node-id')
    expect(exclusions.textContent).not.toContain('node-legacy')
    expect(container.querySelectorAll('[data-testid="download-preview-btn"]')).toHaveLength(1)
    expect(container.querySelectorAll('[data-testid="download-client-subscription-btn"]')).toHaveLength(0)
    const search = container.querySelector('[data-testid="exclusion-search"]') as HTMLInputElement
    search.value = 'capability'
    search.dispatchEvent(new Event('input'))
    await nextTick()
    expect(exclusions.textContent).not.toContain('Tokyo Legacy')
    expect(exclusions.textContent).toContain('safe-node-id')

    post.mockRejectedValueOnce(new Error('Saved source preview unavailable'))
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await flush()
    expect(container.querySelector('[data-testid="preview-error"]')?.textContent).toContain('Saved source preview unavailable')
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    expect(container.querySelector('[data-testid="preview-exclusions"]')).toBeNull()
    container.querySelector<HTMLButtonElement>('[data-testid="export-live-tab"]')!.click()
    await nextTick()
    expect(container.querySelector<HTMLElement>('[data-testid="export-live-panel"]')!.style.display).not.toBe('none')
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')!.value).toBe(`${location.origin}/clash`)
    expect(container.querySelector<HTMLButtonElement>('[data-testid-target="copy-client-subscription-mihomo"]')!.disabled).toBe(false)
    expect(post.mock.calls).toEqual([
      ['/api/v1/publications/preview', { target: 'mihomo' }],
      ['/api/v1/publications/preview', { target: 'mihomo' }],
    ])
    expect(fetch).not.toHaveBeenCalled()

    const select = container.querySelector('[data-testid="preview-target-select"]') as HTMLSelectElement
    select.value = 'surge'
    select.dispatchEvent(new Event('change'))
    await nextTick()
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    expect(container.querySelector('[data-testid="preview-exclusions"]')).toBeNull()
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-surge"]')!.value).toBe(`${location.origin}/surge`)
  })

  it('invalidates the old preview while refreshing and preserves real rejection', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValueOnce(result)
    const state = usePublications('mihomo')
    await state.fetchPreview('mihomo')
    let reject!: (reason: Error) => void
    post.mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail }))
    const refresh = state.fetchPreview('mihomo')
    expect(state.preview.value).toBeNull()
    expect(state.loadingPreview.value).toBe(true)
    reject(new Error('Preview service unavailable'))
    await refresh
    expect(state.preview.value).toBeNull()
    expect(state.error.value).toBe('Preview service unavailable')
    expect(state.loadingPreview.value).toBe(false)
  })

  it('does not silently report a failed browser download as successful', () => {
    const state = usePublications('mihomo')
    vi.stubGlobal('URL', class {
      static createObjectURL() { throw new Error('Browser download unavailable') }
    })
    try {
      expect(() => state.downloadFile('test.yaml', 'config', 'text/plain')).toThrow('Browser download unavailable')
    } finally { vi.unstubAllGlobals() }
  })
})
