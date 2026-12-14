import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { useGroupPreview } from './useGroupPreview'
import { api } from '../../api/client'
import type { GroupDraftPreviewPayload } from './policyTypes'

describe('useGroupPreview Composable', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  const testPayload: GroupDraftPreviewPayload = {
    group_id: 'grp-test',
    expected_revision: 2,
    name: 'Preview Group',
    group_type: 'select',
    sources: [
      { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-1' },
    ],
  }

  it('schedules preview with 250ms debounce and populates snapshot results', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      group_id: 'grp-test',
      revision: 2,
      selection_digest: 'digest-abc',
      node_count: 5,
      member_count: 5,
      candidate_count: 8,
      excluded_count: 3,
      members: [{ node_logical_id: 'node-1', kind: 'manual_node' }],
      diagnostics: [],
    })

    const preview = useGroupPreview()
    preview.schedulePreview(testPayload, 250)

    // Initially not called
    expect(postSpy).not.toHaveBeenCalled()
    expect(preview.snapshotPreview.value).toBeNull()

    // Advance timers by 250ms
    vi.advanceTimersByTime(250)
    await Promise.resolve()

    expect(postSpy).toHaveBeenCalledTimes(1)
    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/groups/preview', expect.objectContaining({
      group_id: 'grp-test',
      expected_revision: 2,
      target: 'mihomo',
    }), expect.objectContaining({ signal: expect.any(AbortSignal) }))

    expect(preview.snapshotPreview.value?.selection_digest).toBe('digest-abc')
    expect(preview.snapshotPreview.value?.member_count).toBe(5)
  })

  it('invalidates previous visible counts immediately while a changed draft waits for debounce', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({ selection_digest: 'old', member_count: 3, members: [], diagnostics: [] })
    const preview = useGroupPreview()
    preview.triggerImmediate(testPayload)
    await Promise.resolve()
    expect(preview.snapshotPreview.value?.member_count).toBe(3)
    preview.schedulePreview({ ...testPayload, name: 'Changed draft' })
    expect(preview.snapshotPreview.value).toBeNull()
    expect(preview.previewLoading.value).toBe(true)
    expect(post).toHaveBeenCalledTimes(1)
    preview.cleanup()
  })

  it('clears a rejected draft’s error before the next debounce starts', async () => {
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('Invalid draft'))
    const preview = useGroupPreview()
    preview.triggerImmediate(testPayload)
    await vi.advanceTimersByTimeAsync(0)
    expect(preview.previewError.value).toContain('Invalid draft')
    preview.schedulePreview({ ...testPayload, name: 'Corrected draft' })
    expect(preview.previewError.value).toBe('')
    expect(preview.previewLoading.value).toBe(true)
    expect(post).toHaveBeenCalledTimes(1)
    preview.cleanup()
  })

  it('clears the previous error synchronously on immediate retry while the new request remains pending', async () => {
    let finish!: (value: unknown) => void
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('First preview failed'))
      .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const preview = useGroupPreview()
    preview.triggerImmediate(testPayload)
    await vi.advanceTimersByTimeAsync(0)
    expect(preview.previewError.value).toContain('First preview failed')
    expect(preview.previewLoading.value).toBe(false)

    preview.triggerImmediate({ ...testPayload, name: 'Retried draft' })
    // No nextTick, microtask or successful response may be required to clear it.
    expect(post).toHaveBeenCalledTimes(2)
    expect(preview.previewError.value).toBe('')
    expect(preview.previewLoading.value).toBe(true)
    expect(preview.snapshotPreview.value).toBeNull()
    expect(preview.previewDiagnostics.value).toEqual([])
    await vi.advanceTimersByTimeAsync(0)
    expect(preview.previewError.value).toBe('')
    expect(preview.previewLoading.value).toBe(true)

    finish({ selection_digest: 'retry', member_count: 2, members: [], diagnostics: [] })
    await vi.advanceTimersByTimeAsync(0)
    expect(preview.previewLoading.value).toBe(false)
    expect(preview.snapshotPreview.value?.selection_digest).toBe('retry')
    expect(preview.previewError.value).toBe('')
  })

  it('passes URL-Test interval and explicit zero tolerance to preview', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      selection_digest: 'urltest-digest',
      node_count: 1,
      members: [],
    })
    const preview = useGroupPreview()

    preview.triggerImmediate({
      ...testPayload,
      group_type: 'urltest',
      urltest_interval: 120,
      urltest_tolerance: 0,
    })
    await Promise.resolve()

    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/groups/preview', expect.objectContaining({
      group_type: 'urltest',
      urltest_interval: 120,
      urltest_tolerance: 0,
    }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
  })

  it('omits URL-Test settings from preview for non-URL-Test groups', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      selection_digest: 'select-digest',
      node_count: 1,
      members: [],
    })
    const preview = useGroupPreview()

    preview.triggerImmediate({
      ...testPayload,
      urltest_interval: 120,
      urltest_tolerance: 0,
    })
    await Promise.resolve()

    const body = postSpy.mock.calls[0]?.[1] as Record<string, unknown>
    expect(body).not.toHaveProperty('urltest_interval')
    expect(body).not.toHaveProperty('urltest_tolerance')
  })

  it('discards stale out-of-order preview response and keeps latest generation', async () => {
    let resolveGen1!: (v: any) => void
    let resolveGen2!: (v: any) => void

    let callCount = 0
    vi.spyOn(api, 'post').mockImplementation(() => {
      callCount++
      if (callCount === 1) {
        return new Promise((r) => { resolveGen1 = r })
      } else {
        return new Promise((r) => { resolveGen2 = r })
      }
    })

    const preview = useGroupPreview()

    // Generation 1
    preview.triggerImmediate({ ...testPayload, name: 'Gen 1' })
    expect(callCount).toBe(1)

    // Generation 2
    preview.triggerImmediate({ ...testPayload, name: 'Gen 2' })
    expect(callCount).toBe(2)
    expect(vi.mocked(api.post).mock.calls[0][2]?.signal?.aborted).toBe(true)
    expect(vi.mocked(api.post).mock.calls[1][2]?.signal?.aborted).toBe(false)

    // Resolve Generation 2 first with 10 members
    resolveGen2({
      selection_digest: 'gen-2-digest',
      member_count: 10,
      node_count: 10,
      members: [],
    })
    await Promise.resolve()

    expect(preview.snapshotPreview.value?.selection_digest).toBe('gen-2-digest')
    expect(preview.snapshotPreview.value?.member_count).toBe(10)

    // Resolve Generation 1 late with 1 member
    resolveGen1({
      selection_digest: 'gen-1-stale-digest',
      member_count: 1,
      node_count: 1,
      members: [],
    })
    await Promise.resolve()

    // Stale generation 1 response must be ignored
    expect(preview.snapshotPreview.value?.selection_digest).toBe('gen-2-digest')
    expect(preview.snapshotPreview.value?.member_count).toBe(10)
  })

  it('aborts immediately during debounce and on disposal without accepting late results', async () => {
    let finish!: (value: unknown) => void
    const post = vi.spyOn(api, 'post').mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const scope = effectScope()
    const preview = scope.run(useGroupPreview)!
    preview.triggerImmediate(testPayload)
    preview.schedulePreview({ ...testPayload, name: 'Changed' })
    expect(post.mock.calls[0][2]?.signal?.aborted).toBe(true)
    finish({ selection_digest: 'stale', members: [] })
    await Promise.resolve()
    expect(preview.snapshotPreview.value).toBeNull()
    await vi.advanceTimersByTimeAsync(250)
    expect(post).toHaveBeenCalledTimes(2)
    scope.stop()
    expect(post.mock.calls[1][2]?.signal?.aborted).toBe(true)
    finish({ selection_digest: 'disposed', members: [] })
    await Promise.resolve()
    expect(preview.snapshotPreview.value).toBeNull()
    expect(preview.previewLoading.value).toBe(false)
  })

  it('invalidates preview and clears pending requests on cleanup', () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({})
    const preview = useGroupPreview()

    preview.schedulePreview(testPayload, 250)
    preview.invalidatePreview()

    vi.advanceTimersByTime(300)
    expect(postSpy).not.toHaveBeenCalled()
    expect(preview.snapshotPreview.value).toBeNull()
  })

  it('records preview error on request failure without crashing', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(new Error('Network timeout'))
    const preview = useGroupPreview()

    preview.triggerImmediate(testPayload)
    await Promise.resolve()

    expect(preview.previewError.value).toBe('成员预览失败: Network timeout')
    expect(preview.previewLoading.value).toBe(false)
  })

  it('sanitizes sensitive tokens in preview error without leaking credentials', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(new Error('Authentication failed with token secret-token-1234567890'))
    const preview = useGroupPreview()

    preview.triggerImmediate(testPayload)
    await Promise.resolve()

    expect(preview.previewError.value).toContain('成员预览失败')
    expect(preview.previewError.value).not.toContain('secret-token-1234567890')
    expect(preview.previewError.value).toContain('[REDACTED]')
    expect(preview.previewLoading.value).toBe(false)
  })
})
