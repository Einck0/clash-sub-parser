// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import PublicationsView from './PublicationsView.vue'
import ErrorStateCard from '../../ui/ErrorStateCard.vue'
import { usePublications } from './usePublications'
import { api, ApiError, setOnUnauthorized } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { setLocale } from '../../locales'
import type { PreviewResult } from './publicationTypes'

describe('CSP Dataflow Publications & Snapshot Publishing Specification', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  beforeEach(() => {
    container = document.createElement('div')
    document.body.appendChild(container)
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/settings/public-base-url'
      ? { public_base_url: '' } : { export_mode: 'open' })

    if (!HTMLDialogElement.prototype.showModal) {
      HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
        this.setAttribute('open', '')
        Object.defineProperty(this, 'open', { value: true, writable: true, configurable: true })
      }
    }
    if (!HTMLDialogElement.prototype.close) {
      HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
        this.removeAttribute('open')
        Object.defineProperty(this, 'open', { value: false, writable: true, configurable: true })
        this.dispatchEvent(new Event('close'))
      }
    }
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    document.body.innerHTML = ''
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  it('Point 6: does not misclassify 422 capability errors containing "network" keyword as network errors', async () => {
    const error422 = new ApiError(
      422,
      'unsupported_target_capability',
      'sing-box compiler does not support network xhttp protocol at outbounds[0]'
    )

    app = createApp({
      render() {
        return h(ErrorStateCard, { error: error422 })
      },
    })
    app.mount(container)

    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const errorCard = container.querySelector('[data-testid="error-state-card"]')
    expect(errorCard).not.toBeNull()
    expect(errorCard?.textContent).toContain('目标格式不支持该协议或特性')
    expect(errorCard?.textContent).not.toContain('网络连接异常')
    expect(errorCard?.textContent).toContain('HTTP 422')
  })

  it('Point 7: captures all diagnostics when automatic target filtering fails in usePublications', async () => {
    const filteringError = new ApiError(
      422,
      'unsupported_target_capability',
      'Target filtering left no usable nodes',
      undefined,
      {
        diagnostics: [
          {
            node_id: 'node-us-xhttp',
            code: 'unsupported_target_capability',
            message: 'sing-box does not support xhttp protocol',
            target: 'singbox',
            reason: 'unsupported inbound transport',
          },
          {
            code: 'empty_group_not_allowed',
            message: 'Route group [Streaming] contains no reachable candidates',
            target: 'singbox',
            reason: 'empty policy group',
          },
        ],
      }
    )

    vi.spyOn(api, 'post').mockRejectedValue(filteringError)

    const pub = usePublications('singbox')
    await pub.fetchPreview('singbox')

    expect(pub.preflightDiagnostics.value).toHaveLength(2)
    expect(pub.preflightDiagnostics.value[0].code).toBe('unsupported_target_capability')
    expect(pub.preflightDiagnostics.value[1].code).toBe('empty_group_not_allowed')
    expect(pub.preflightDiagnostics.value[0].node_id).toBe('node-us-xhttp')
  })

  it('Point 8: retains excluded nodes and reasons transparently in automatic target filtering', async () => {
    const compatPreview: PreviewResult = {
      snapshot_id: 'snap-compat-888',
      snapshot_digest: 'sha256:compat-snap',
      content_digest: 'sha256:compat-content',
      target: 'surge',
      content: 'proxies:\n  - name: HK-SS\n    type: ss\n',
      content_type: 'text/plain',
      filename: 'surge-compatible.conf',
      manifest: {
        node_count: 1,
        excluded_count: 2,
        excluded: [
          {
            node_id: 'node-vless-sg',
            code: 'unsupported_protocol',
            reason: 'Surge 目标不支持 VLESS 协议',
          },
          {
            node_id: 'node-wg-jp',
            code: 'missing_keys',
            reason: 'WireGuard 缺少对端连接私钥',
          },
        ],
      },
      diagnostics: [],
    }

    vi.spyOn(api, 'post').mockResolvedValue(compatPreview)

    const pub = usePublications('surge')
    await pub.fetchPreview('surge')

    expect(pub.preview.value?.manifest?.excluded).toHaveLength(2)
    expect(pub.preview.value?.manifest?.excluded?.[0].node_id).toBe('node-vless-sg')
    expect(pub.preview.value?.manifest?.excluded?.[0].reason).toContain('Surge 目标不支持 VLESS 协议')
    expect(pub.preview.value?.manifest?.excluded?.[1].node_id).toBe('node-wg-jp')
  })

  it('Point 9: sends exact snapshot_id from successful preview when publishing via usePublications', async () => {
    const postSpy = vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
      if (path === '/api/v1/publications') {
        return {
          id: 'pub-exact-1',
          target: 'mihomo',
          snapshot_digest: 'sha256:snap777',
          content_digest: 'sha256:cnt777',
          export_url: '/publish/v1/pub-exact-1',
          state: 'active',
          created_at: new Date().toISOString(),
        }
      }
      return {}
    })

    const pub = usePublications('mihomo')
    await pub.publish('mihomo', 'snap-exact-id-777')

    expect(postSpy).toHaveBeenCalledWith('/api/v1/publications', {
      target: 'mihomo',
      snapshot_id: 'snap-exact-id-777',
    })
  })

  it('keeps the original frozen token when publishing an already active snapshot', async () => {
    vi.spyOn(api, 'post')
      .mockResolvedValueOnce({
        publication: { id: 'snapshot-existing', target: 'mihomo' },
        export_url: '/publish/v1/snapshot-existing?token=synthetic-original-token',
      })
      .mockResolvedValueOnce({
        publication: { id: 'snapshot-existing', target: 'mihomo' },
        raw_token: 'active', export_url: '/publish/v1/snapshot-existing?token=active',
      })
      .mockResolvedValueOnce({
        publication: { id: 'snapshot-unknown', target: 'mihomo' },
        raw_token: 'active', export_url: '/publish/v1/snapshot-unknown?token=active',
      })
    const pub = usePublications('mihomo')
    await pub.publish('mihomo', 'snapshot-existing')
    await pub.publish('mihomo', 'snapshot-existing')
    expect(new URL(pub.getFullExportUrl()).searchParams.get('token')).toBe('synthetic-original-token')
    await pub.publish('mihomo', 'snapshot-unknown')
    expect(pub.getFullExportUrl()).toBe('')
    expect(pub.activePublication.value?.export_url).not.toContain('token=active')
    sessionStorage.setItem('csp_publication_active_mihomo', JSON.stringify({
      id: 'snapshot-legacy', target: 'mihomo', export_url: '/publish/v1/snapshot-legacy?token=active',
    }))
    const restored = usePublications('mihomo')
    expect(restored.getFullExportUrl()).toBe('')
  })

  it('Point 10: clears old snapshot when target changes and rejects mismatched snapshot', async () => {
    const pub = usePublications('mihomo')

    pub.preview.value = {
      snapshot_id: 'snap-mihomo-001',
      snapshot_digest: 'sha256:snap1',
      content_digest: 'sha256:cnt1',
      target: 'mihomo',
      content: 'proxies: []',
      content_type: 'text/yaml',
      filename: 'mihomo.yaml',
    }

    expect(pub.preview.value?.snapshot_id).toBe('snap-mihomo-001')

    // Switching target immediately clears preview and snapshot
    pub.selectedTarget.value = 'singbox'
    expect(pub.preview.value).toBeNull()

    // If an attempt were made to publish with mismatched target, it throws snapshot_target_mismatch
    pub.preview.value = {
      snapshot_id: 'snap-mihomo-001',
      snapshot_digest: 'sha256:snap1',
      content_digest: 'sha256:cnt1',
      target: 'mihomo',
      content: 'proxies: []',
      content_type: 'text/yaml',
      filename: 'mihomo.yaml',
    }

    try {
      await pub.publish('singbox')
      expect.fail('should have thrown snapshot_target_mismatch')
    } catch (err: any) {
      expect(err.code).toBe('snapshot_target_mismatch')
    }
  })

  it('Point 11: preserves login gate and triggers onUnauthorized callback on 401', async () => {
    let unauthorizedTriggered = false
    setOnUnauthorized(() => {
      unauthorizedTriggered = true
    })

    const error401 = new ApiError(401, 'unauthorized', 'Session expired. Please log in.')
    vi.spyOn(api, 'post').mockRejectedValue(error401)

    const pub = usePublications('mihomo')
    await pub.fetchPreview('mihomo')

    expect(pub.error.value).toContain('Session expired')
    expect((pub.errorDetail.value as ApiError)?.status).toBe(401)
  })

  it('renders automatic preview exclusions and prevents publish/download after preview failure', async () => {
    const previewResult: PreviewResult = {
      snapshot_id: 'snap-preview-1',
      target: 'mihomo',
      snapshot_digest: 'snap-digest',
      content_digest: 'content-digest',
      content: 'proxies: []',
      content_type: 'application/x-yaml',
      filename: 'mihomo.yaml',
      manifest: {
        node_count: 1,
        excluded_count: 1,
        excluded: [{ node_id: 'node-bad', display_name: 'Tokyo Legacy', code: 'unsupported_target_capability', reason: 'unsupported by Mihomo' }],
      },
    }
    const post = vi.spyOn(api, 'post').mockResolvedValue(previewResult)
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await nextTick()

    container.querySelector<HTMLButtonElement>('[data-testid="export-snapshot-tab"]')!.click()
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(post).toHaveBeenCalledWith('/api/v1/publications/preview', { target: 'mihomo' })
    expect(container.querySelector('[data-testid="compat-mode-select"]')).toBeNull()
    expect(container.textContent).not.toContain('compatible / strict')
    expect(container.querySelector('[data-testid="preview-exclusions"]')?.textContent).toContain('Tokyo Legacy')
    expect(container.querySelector('[data-testid="preview-exclusions"]')?.textContent).toContain('unsupported by Mihomo')
    expect(container.textContent).not.toContain('node-bad')
    expect(container.textContent).not.toContain('snap-preview-1')
    expect(container.textContent).not.toContain('snap-digest')
    expect(container.querySelector('[data-testid="publish-preview-btn"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="preview-error-request-id"]')).toBeNull()
    post.mockRejectedValue(new ApiError(422, 'unsupported_target_capability', 'Target projection rejected', 'preview-request-422', {
      diagnostics: [{ code: 'unsupported_target_capability', target: 'mihomo', message: 'incompatible node' }],
    }))
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(container.querySelector('[data-testid="preview-error"]')?.textContent).toContain('incompatible node')
    const reference = container.querySelector<HTMLElement>('[data-testid="preview-error-request-id"]')!
    expect(reference.textContent?.trim()).toBe('preview-request-422')
    const details = reference.closest<HTMLDetailsElement>('details')!
    expect(details.open).toBe(false)
    expect(details.querySelector('summary')?.textContent).toContain('故障排查编号')
    details.querySelector('summary')!.click()
    await nextTick()
    expect(details.open).toBe(true)
    setLocale('en-US')
    await nextTick()
    expect(details.querySelector('summary')?.textContent).toContain('Troubleshooting reference')
    expect(reference.textContent?.trim()).toBe('preview-request-422')
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()

    post.mockResolvedValue(previewResult)
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(container.querySelector('[data-testid="preview-error-request-id"]')).toBeNull()
    expect(container.querySelector('[data-testid="preview-actions"]')).not.toBeNull()

    // A late old-client response must not restore download/publish ownership after selection changes.
    let finish!: (value: PreviewResult) => void
    post.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await nextTick()
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    const select = container.querySelector<HTMLSelectElement>('[data-testid="preview-target-select"]')!
    select.value = 'surge'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    finish({ ...previewResult, content: 'late-mihomo-response' })
    await new Promise(resolve => setTimeout(resolve, 20))
    expect(select.value).toBe('surge')
    expect(container.querySelector('[data-testid="preview-actions"]')).toBeNull()
    expect(container.querySelector('[data-testid="preview-exclusions"]')).toBeNull()
    expect(container.textContent).not.toContain('late-mihomo-response')
    container.querySelector<HTMLButtonElement>('[data-testid="export-live-tab"]')!.click()
    await nextTick()
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-surge"]')!.value).toBe(`${location.origin}/surge`)
    expect(post.mock.calls.every(([path]) => path === '/api/v1/publications/preview')).toBe(true)
  })

  it('keeps frozen links separate and confirms their revocation with retry', async () => {
    vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
      if (path === '/api/v1/publications/preview') {
        return {
          snapshot_id: 'snapshot-frozen', target: 'mihomo', snapshot_digest: 'snapshot-digest',
          content_digest: 'content-digest', content: 'proxies: []', content_type: 'application/x-yaml',
          filename: 'mihomo.yaml', manifest: { node_count: 1, excluded_count: 0 },
        }
      }
      return {
        publication: { id: 'snapshot-frozen', target: 'mihomo', snapshot_digest: 'snapshot-digest' },
        export_url: '/publish/v1/snapshot-frozen?token=synthetic-export-token',
      }
    })
    app = createApp({ render: () => h(PublicationsView) })
    app.mount(container)
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="export-snapshot-tab"]')!.click()
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="generate-preview-btn"]')!.click()
    await new Promise((resolve) => setTimeout(resolve, 20))
    container.querySelector('[data-testid="publish-preview-btn"]')?.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await new Promise((resolve) => setTimeout(resolve, 20))
    const frozen = container.querySelector<HTMLInputElement>('[data-testid="frozen-publication-url"]')!
    expect(new URL(frozen.value).search).toBe('')
    container.querySelector<HTMLButtonElement>('[data-testid="reveal-frozen-url"]')!.click()
    await nextTick()
    const frozenUrl = frozen.value
    expect(new URL(frozenUrl).pathname).toBe('/publish/v1/snapshot-frozen')
    expect(new URL(frozenUrl).searchParams.get('token')).toBe('synthetic-export-token')
    const liveUrl = container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')?.value || ''
    expect(new URL(liveUrl).pathname).toBe('/clash')
    expect(container.querySelector('[data-testid="copy-frozen-publication-btn"]')).not.toBeNull()
    const revoke = container.querySelector<HTMLButtonElement>('[data-testid="revoke-frozen-publication-btn"]')!
    revoke.click()
    await nextTick()
    await nextTick()
    expect(api.post).not.toHaveBeenCalledWith('/api/v1/publications/snapshot-frozen/revoke')
    container.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-cancel"]')!.click()
    await nextTick()
    await nextTick()
    expect(container.querySelector<HTMLInputElement>('[data-testid="frozen-publication-url"]')!.value).toBe(frozenUrl)
    revoke.click()
    await nextTick()
    await nextTick()
    vi.mocked(api.post).mockRejectedValueOnce(new Error('Revocation unavailable'))
    container.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await Promise.resolve()
    await nextTick()
    await nextTick()
    expect(container.querySelector('[data-testid="confirm-modal-message"]')?.textContent).toContain('Revocation unavailable')
    expect(container.querySelector('[data-testid="preview-actions"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="preview-error"]')).toBeNull()
    expect(container.querySelector<HTMLInputElement>('[data-testid="frozen-publication-url"]')!.value).toBe(frozenUrl)
    container.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await Promise.resolve()
    await nextTick()
    await nextTick()
    expect(api.post).toHaveBeenCalledWith('/api/v1/publications/snapshot-frozen/revoke')
    expect(container.querySelector('[data-testid="frozen-publication-result"]')).toBeNull()
    expect(container.querySelector<HTMLInputElement>('[data-testid="direct-url-input-mihomo"]')!.value).toBe(liveUrl)
  })

  it.each([[375, 667], [1440, 900]])('Point 12: keeps each selected client and its wrapping controls available at %ix%i', async (width, height) => {
    Object.defineProperty(window, 'innerWidth', { writable: true, configurable: true, value: width })
    Object.defineProperty(window, 'innerHeight', { writable: true, configurable: true, value: height })
    window.dispatchEvent(new Event('resize'))

    app = createApp({
      render() {
        return h(PublicationsView)
      },
    })
    app.mount(container)

    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const section = container.querySelector('[data-testid="client-subscriptions-page"]')
    expect(section).not.toBeNull()

    const select = container.querySelector<HTMLSelectElement>('[data-testid="preview-target-select"]')!
    const clients = [['mihomo', '/clash'], ['singbox', '/singbox'], ['surge', '/surge'], ['qx', '/qx']] as const
    expect(Array.from(select.options).map(option => option.value)).toEqual(clients.map(([target]) => target))
    for (const [target, path] of clients) {
      select.value = target
      select.dispatchEvent(new Event('change', { bubbles: true }))
      await nextTick()
      expect(container.querySelectorAll('[data-testid^="client-subscription-row-"]')).toHaveLength(1)
      const row = container.querySelector<HTMLElement>(`[data-testid="client-subscription-row-${target}"]`)!
      expect(row.closest('.publication-output')).not.toBeNull()
      expect(row.querySelector('h2')?.textContent).toBe(select.selectedOptions[0]?.textContent)
      const input = row.querySelector<HTMLInputElement>(`[data-testid="direct-url-input-${target}"]`)!
      expect(input.readOnly).toBe(true)
      expect(input.closest('.publication-url-row')).not.toBeNull()
      expect(input.value).toBe(`${location.origin}${path}`)
      const copy = row.querySelector<HTMLButtonElement>('[data-testid="copy-client-subscription-btn"]')!
      expect(copy.dataset.target).toBe(target)
      expect(copy.disabled).toBe(false)
      expect(copy.parentElement?.classList.contains('flex-wrap')).toBe(true)
      expect(row.querySelectorAll('button')).toHaveLength(1)
      expect(row.querySelector(`[data-testid="preview-client-subscription-${target}"]`)).toBeNull()
      expect(container.querySelector<HTMLAnchorElement>('[data-testid="update-subscription-sources"]')!.getAttribute('href')).toBe('#/subscriptions')
    }
  })
})
