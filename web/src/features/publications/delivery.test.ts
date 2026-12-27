// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { ApiError, api } from '@/api/client'
import { session } from '@/features/auth/session'
import LiveLinks from './LiveLinks.vue'
import { activate, links, prepare, readPublication, revoke } from './delivery'
import Snapshot from './Snapshot.vue'

// The service raw PublishResult shape (internal/application/publication/types.go).
// content_digest/snapshot_digest are top-level, publication has no export_url.
const rawPublishResult = {
  publication: {
    id: 'snap-1',
    revision_id: 'rev-1',
    target: 'mihomo',
    state: 'active',
    snapshot_digest: 'sd-1',
    content_digest: 'cd-1',
    content_type: 'application/x-yaml',
    filename: 'mihomo.yaml',
    created_at: '2026-12-27T10:00:00Z',
  },
  raw_token: 'secret-token-1',
  export_url: '/publish/v1/snap-1?token=secret-token-1',
  content_digest: 'cd-1',
  snapshot_digest: 'sd-1',
  content_type: 'application/x-yaml',
  filename: 'mihomo.yaml',
  size: 42,
  snapshot_id: 'snap-1',
}

const preview = {
  snapshot_id: 'snap-1',
  target: 'mihomo',
  snapshot_digest: 'sd-1',
  content_digest: 'cd-1',
  content: 'mixed-port: 7890\n',
  content_type: 'application/x-yaml',
  filename: 'mihomo.yaml',
  manifest: {
    node_count: 2,
    excluded_count: 0,
    included: [{ node_id: 'node-1' }, { node_id: 'node-2' }],
  },
  diagnostics: [],
}

type Preview = Parameters<typeof activate>[0]

const detailEnvelope = {
  publication: {
    id: 'snap-1',
    revision_id: 'rev-1',
    target: 'mihomo',
    state: 'active',
    snapshot_digest: 'sd-1',
    content_digest: 'cd-1',
    content_type: 'application/x-yaml',
    filename: 'mihomo.yaml',
    created_at: '2026-12-27T10:00:00Z',
  },
  export_url: '/publish/v1/snap-1',
}

function abortController() {
  return new AbortController()
}

async function flush() {
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
}

describe('publication delivery API boundary', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('prepare posts preflight then preview with exact target payloads and returns raw preview', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [], snapshot_digest: 'sd-1' })
      .mockResolvedValueOnce(preview)
    const signal = abortController().signal

    const result = await prepare('mihomo', false, signal)

    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', { target: 'mihomo' }, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', { target: 'mihomo' }, { signal })
    expect(result).toEqual(preview)
    expect(result.snapshot_id).toBe('snap-1')
    expect(result.snapshot_digest).toBe('sd-1')
    expect(result.content_digest).toBe('cd-1')
    expect(result.content).toContain('mixed-port')
    expect(result.manifest.node_count).toBe(2)
  })

  it('prepare sends the same prune-enabled payload to preflight and preview for Mihomo', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce({ ...preview, target: 'mihomo' })
    const signal = abortController().signal

    await prepare('mihomo', true, signal)

    const payload = { target: 'mihomo', prune_unavailable_optional_groups: true }
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', payload, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', payload, { signal })
  })

  it.each(['singbox', 'surge', 'qx'] as const)('does not send prune for %s even when prune is requested', async target => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target, diagnostics: [] })
      .mockResolvedValueOnce({ ...preview, target })
    const signal = abortController().signal

    await prepare(target, true, signal)

    const payload = { target }
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/preflight', payload, { signal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/publications/preview', payload, { signal })
  })

  it('prepare blocks on preflight forbidden without calling preview', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({
        allowed: false,
        target: 'mihomo',
        diagnostics: [{ severity: 'error', code: 'risk_blocked', message: 'Blocked by policy' }],
      })

    await expect(prepare('mihomo', false, abortController().signal)).rejects.toThrow()
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/v1/publications/preflight',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
  })

  it('prepare propagates preview rejection without activating or retrying', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockRejectedValueOnce(new ApiError(422, 'capability_validation_failed', 'unsupported target capability'))

    await expect(prepare('mihomo', false, abortController().signal)).rejects.toMatchObject({
      status: 422,
      code: 'capability_validation_failed',
    })
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(
      1,
      '/api/v1/publications/preflight',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
    expect(post).toHaveBeenNthCalledWith(
      2,
      '/api/v1/publications/preview',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
  })

  it('activate posts only target and snapshot_id and returns the service raw PublishResult', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValueOnce(rawPublishResult)
    const signal = abortController().signal

    const result = await activate(preview as Preview, signal)

    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/v1/publications',
      { target: 'mihomo', snapshot_id: 'snap-1' },
      { signal },
    )
    expect(result).toEqual(rawPublishResult)
    expect(result.publication.id).toBe('snap-1')
    expect(result.raw_token).toBe('secret-token-1')
  })

  it('activate does not resubmit after a 409 conflict or retry internally', async () => {
    const conflict = new ApiError(409, 'publication_conflict', 'already active')
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(conflict)
    const signal = abortController().signal

    await expect(activate(preview as Preview, signal)).rejects.toBe(conflict)
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/v1/publications',
      { target: 'mihomo', snapshot_id: 'snap-1' },
      { signal },
    )
  })

  it('covers four distinct targets through prepare and activate with per-target output', async () => {
    const targets = ['mihomo', 'singbox', 'surge', 'qx'] as const
    const outputs = {
      mihomo: { content: 'mixed-port: 7890\n', filename: 'mihomo.yaml', content_type: 'application/yaml' },
      singbox: { content: '{"outbounds":[]}', filename: 'sing-box.json', content_type: 'application/json' },
      surge: { content: '[General]\n', filename: 'surge.conf', content_type: 'text/plain; charset=utf-8' },
      qx: { content: '[general]\n', filename: 'quantumult-x.conf', content_type: 'text/plain; charset=utf-8' },
    }

    const post = vi.spyOn(api, 'post')
    for (const target of targets) {
      const out = outputs[target]
      const snapshotId = `snap-${target}`
      const metadata = {
        filename: out.filename,
        content_type: out.content_type,
        snapshot_digest: `sd-${target}`,
        content_digest: `cd-${target}`,
      }
      post
        .mockResolvedValueOnce({ allowed: true, target, diagnostics: [] })
        .mockResolvedValueOnce({
          ...preview,
          snapshot_id: snapshotId,
          target,
          content: out.content,
          ...metadata,
        })
        .mockResolvedValueOnce({
          ...rawPublishResult,
          snapshot_id: snapshotId,
          ...metadata,
          publication: { ...rawPublishResult.publication, id: snapshotId, target, ...metadata },
        })

      const draft = await prepare(target, false, abortController().signal)
      expect(draft.target).toBe(target)
      expect(draft.content).toBe(out.content)
      expect(draft.filename).toBe(out.filename)
      expect(draft.content_digest).toBe(`cd-${target}`)

      const activated = await activate(draft as Preview, abortController().signal)
      expect(activated.publication.target).toBe(target)
      expect(activated.publication.id).toBe(snapshotId)
      expect(activated.snapshot_id).toBe(snapshotId)
      expect(activated.publication.filename).toBe(out.filename)
      expect(activated.publication.snapshot_digest).toBe(draft.snapshot_digest)
      expect(activated.publication.content_digest).toBe(draft.content_digest)
    }

    expect(post).toHaveBeenCalledTimes(12)
    for (const target of targets) {
      expect(post).toHaveBeenCalledWith(
        '/api/v1/publications/preflight',
        { target },
        { signal: expect.any(AbortSignal) },
      )
      expect(post).toHaveBeenCalledWith(
        '/api/v1/publications/preview',
        { target },
        { signal: expect.any(AbortSignal) },
      )
      expect(post).toHaveBeenCalledWith(
        '/api/v1/publications',
        { target, snapshot_id: `snap-${target}` },
        { signal: expect.any(AbortSignal) },
      )
    }
  })

  it('activate consumes only the original draft snapshot_id, not later prepare results or settings changes', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce(preview)
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce({ ...preview, snapshot_id: 'snap-2', content: 'mixed-port: 7891\n', content_digest: 'cd-2' })
      .mockResolvedValueOnce(rawPublishResult)

    const draft1 = await prepare('mihomo', false, abortController().signal)
    const draft2 = await prepare('mihomo', false, abortController().signal)
    expect(draft1.snapshot_id).toBe('snap-1')
    expect(draft2.snapshot_id).toBe('snap-2')

    // Simulate unrelated settings mutations between prepare and activate; none are read by activate.
    const put = vi.spyOn(api, 'put')
    const patch = vi.spyOn(api, 'patch')
    const get = vi.spyOn(api, 'get')

    const activated = await activate(draft1 as Preview, abortController().signal)
    expect(activated.snapshot_id).toBe('snap-1')
    expect(post).toHaveBeenNthCalledWith(
      5,
      '/api/v1/publications',
      { target: 'mihomo', snapshot_id: 'snap-1' },
      { signal: expect.any(AbortSignal) },
    )
    expect(post.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(1)
    expect(put).not.toHaveBeenCalled()
    expect(patch).not.toHaveBeenCalled()
    expect(get).not.toHaveBeenCalled()
  })

  it('readPublication gets detail and returns the inner publication without activating or manufacturing a token', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValueOnce(detailEnvelope)
    const post = vi.spyOn(api, 'post')
    const signal = abortController().signal

    const publication = await readPublication('snap-1', signal)

    expect(get).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith('/api/v1/publications/snap-1', { signal })
    expect(publication).toEqual(detailEnvelope.publication)
    expect(publication).not.toHaveProperty('export_url')
    expect(post).not.toHaveBeenCalled()
  })

  it('readPublication re-reads an activated publication and reflects revoked state from GET', async () => {
    const get = vi.spyOn(api, 'get')
      .mockResolvedValueOnce(detailEnvelope)
      .mockResolvedValueOnce({
        ...detailEnvelope,
        publication: { ...detailEnvelope.publication, state: 'revoked', revoked_at: '2026-12-27T10:05:00Z' },
      })
    const post = vi.spyOn(api, 'post')

    const active = await readPublication('snap-1', abortController().signal)
    expect(active.state).toBe('active')

    const revoked = await readPublication('snap-1', abortController().signal)
    expect(revoked.state).toBe('revoked')
    expect(revoked.revoked_at).toBe('2026-12-27T10:05:00Z')
    expect(get).toHaveBeenNthCalledWith(1, '/api/v1/publications/snap-1', { signal: expect.any(AbortSignal) })
    expect(get).toHaveBeenNthCalledWith(2, '/api/v1/publications/snap-1', { signal: expect.any(AbortSignal) })
    expect(post).not.toHaveBeenCalled()
  })

  it('revoke revokes a publication or subscription link through their distinct endpoints', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ id: 'snap-1', state: 'revoked', revoked_at: '2026-12-27T10:05:00Z' })
      .mockResolvedValueOnce({ id: 'link-1', state: 'revoked', revoked_at: '2026-12-27T10:06:00Z' })
    const get = vi.spyOn(api, 'get')
    const pubSignal = abortController().signal
    const linkSignal = abortController().signal

    await revoke('snap-1', 'publication', pubSignal)
    await revoke('link-1', 'link', linkSignal)

    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenNthCalledWith(1, '/api/v1/publications/snap-1/revoke', undefined, { signal: pubSignal })
    expect(post).toHaveBeenNthCalledWith(2, '/api/v1/subscription-links/link-1/revoke', undefined, { signal: linkSignal })
    expect(get).not.toHaveBeenCalled()
  })
})

describe('LiveLinks name search routing safety', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  let router: ReturnType<typeof createRouter>

  beforeEach(() => {
    vi.restoreAllMocks()
    root = document.createElement('div')
    document.body.append(root)
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    root.remove()
    vi.restoreAllMocks()
  })

  it('keeps pasted credential URLs out of the route and history, then resumes ordinary name search', async () => {
    const fixtures = [
      { id: 'link-alpha', target: 'mihomo', label: 'Alpha office', is_default: false, state: 'active', created_at: '2026-12-27T10:00:00Z', updated_at: '2026-12-27T10:00:00Z' },
      { id: 'link-beta', target: 'singbox', label: 'Beta lab', is_default: false, state: 'active', created_at: '2026-12-27T10:01:00Z', updated_at: '2026-12-27T10:01:00Z' },
    ]
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === links) return structuredClone(fixtures)
      throw new Error(`unexpected GET ${path}`)
    })
    router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/publications', name: 'publications', component: LiveLinks }],
    })
    await router.push('/publications')
    await router.isReady()
    app = createApp({ render: () => h(RouterView) })
    app.use(router)
    app.mount(root)
    await vi.waitFor(() => expect(root.textContent).toContain('Beta lab'))

    const search = root.querySelector<HTMLInputElement>('input[type="search"]')!
    search.value = 'Alpha'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.name).toBe('Alpha'))
    expect(root.textContent).toContain('Alpha office')
    expect(root.textContent).not.toContain('Beta lab')

    const pastedAddress = 'https://example.invalid/subscribe/v1/link-alpha?token=synthetic-only-token'
    search.value = pastedAddress
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(router.currentRoute.value.query.name).toBe('Alpha')
    expect(router.currentRoute.value.fullPath).not.toContain(pastedAddress)
    expect(router.currentRoute.value.fullPath).not.toContain('synthetic-only-token')
    expect(router.options.history.location).not.toContain(pastedAddress)
    expect(router.options.history.location).not.toContain('synthetic-only-token')

    search.value = 'Beta'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.waitFor(() => expect(router.currentRoute.value.query.name).toBe('Beta'))
    expect(root.textContent).toContain('Beta lab')
    expect(root.textContent).not.toContain('Alpha office')
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/publications')).toHaveLength(0)
  })
})

describe('Snapshot publication component safety', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  let priorGeneration = 0
  const secret = 'secret-node-credential-X9'
  const sensitivePreview = {
    ...preview,
    content: `mixed-port: 7890\npassword: ${secret}\n`,
  }

  beforeEach(() => {
    vi.restoreAllMocks()
    document.body.innerHTML = ''
    priorGeneration = session.generation
    root = document.createElement('div')
    document.body.append(root)
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    session.generation = priorGeneration
    root.remove()
    vi.restoreAllMocks()
  })

  it('keeps sensitive preview content out of the DOM until explicit prepare and requires confirmation before activation', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce(sensitivePreview)
    app = createApp({ render: () => h(Snapshot, { id: 'new' }) })
    app.mount(root)
    await flush()

    expect(root.textContent).not.toContain(secret)
    expect(document.body.textContent).not.toContain(secret)
    expect(root.querySelector('button[data-prepare]')).not.toBeNull()
    expect(root.querySelector('button[data-activate]')).toBeNull()

    root.querySelector<HTMLButtonElement>('button[data-prepare]')!.click()
    await flush()

    expect(post).toHaveBeenNthCalledWith(
      1,
      '/api/v1/publications/preflight',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
    expect(post).toHaveBeenNthCalledWith(
      2,
      '/api/v1/publications/preview',
      { target: 'mihomo' },
      { signal: expect.any(AbortSignal) },
    )
    expect(root.textContent).not.toContain(secret)
    expect(document.body.textContent).not.toContain(secret)
    expect(root.querySelector('button[data-activate]')).not.toBeNull()
    expect(post.mock.calls.some(([path]) => path === '/api/v1/publications')).toBe(false)

    root.querySelector<HTMLButtonElement>('button[data-activate]')!.click()
    await flush()
    expect(document.body.querySelector('[role="dialog"]')).not.toBeNull()
    expect(document.body.textContent).not.toContain(secret)
    expect(post.mock.calls.some(([path]) => path === '/api/v1/publications')).toBe(false)
  })

  it('destroys draft activation eligibility when session generation advances', async () => {
    const post = vi.spyOn(api, 'post')
      .mockResolvedValueOnce({ allowed: true, target: 'mihomo', diagnostics: [] })
      .mockResolvedValueOnce(sensitivePreview)
    app = createApp({ render: () => h(Snapshot, { id: 'new' }) })
    app.mount(root)
    await flush()

    root.querySelector<HTMLButtonElement>('button[data-prepare]')!.click()
    await flush()
    expect(root.querySelector('button[data-activate]')).not.toBeNull()

    session.generation += 1
    await flush()

    expect(root.querySelector('button[data-activate]')).toBeNull()
    expect(root.textContent).not.toContain(secret)
    expect(document.body.textContent).not.toContain(secret)
    expect(post).toHaveBeenCalledTimes(2)
  })
})
