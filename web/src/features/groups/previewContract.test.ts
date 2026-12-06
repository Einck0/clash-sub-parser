// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { blankGroup, newSource, type GroupDraft } from './groupModel'
import { useDraftPreview } from './useDraftPreview'
import { deferred, failure, json, mountSetup } from './routingTestSupport'

const previewData = (name: string, diagnostics: unknown = null) => ({ revision: 3, selection_digest: 'synthetic', members: name ? [{ kind: 'builtin', display_name: name, builtin_name: 'PASS', position: 0 }] : [], member_count: name ? 1 : 0, node_count: 0, candidate_count: 0, excluded_count: 0, diagnostics })
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined; vi.useRealTimers() })

describe('new group preview consumer', () => {
  it('sends the strict preview contract, preserves dynamic sources, and accepts null diagnostics and empty members', async () => {
    const draft = ref<GroupDraft | null>(null)
    let diagnostics: unknown = null
    const fixture = await mountSetup(() => useDraftPreview(() => draft.value, () => ({ id: 'group-1', revision: 3 }), () => 'mihomo'), request => {
      const allowed = ['name', 'group_type', 'urltest_interval', 'urltest_tolerance', 'empty_fallback_pass', 'inherit_global_filter', 'sources', 'target', 'group_id', 'expected_revision']
      const unknown = Object.keys(request.body as object).some(key => !allowed.includes(key))
      return unknown ? failure(400) : json(previewData('', diagnostics))
    })
    cleanup = fixture.dispose
    draft.value = { ...blankGroup(), name: 'Exact draft', group_type: 'urltest', position: 42, sources: [{ ...newSource('regex'), pattern: '(?<=HK)01', position: 7 }] }
    await fixture.value.run()
    const request = fixture.requests.find(item => item.path.endsWith('/preview'))!
    expect(request.method).toBe('POST')
    expect(request.body).not.toHaveProperty('position')
    expect(request.body).toMatchObject({ group_id: 'group-1', expected_revision: 3, group_type: 'urltest', urltest_interval: 300, urltest_tolerance: 50, sources: [{ position: 0, kind: 'regex', pattern: '(?<=HK)01' }] })
    expect(fixture.value.error.value).toBe('')
    expect(fixture.value.result.value).toMatchObject({ members: [], diagnostics: [], member_count: 0 })
    diagnostics = [{ severity: 'warning', code: 'empty_group_pass' }]
    await fixture.value.run()
    expect(fixture.value.result.value?.diagnostics).toEqual(diagnostics)
    diagnostics = { malformed: true }
    await fixture.value.run()
    expect(fixture.value.error.value).toBe('failed')
    expect(fixture.value.result.value).toBeNull()
  })

  it('drops late results after draft/target/group/close/session changes even when fetch ignores abort', async () => {
    const draft = ref<GroupDraft | null>(null)
    const identity = ref({ id: 'group-1', revision: 1 })
    const target = ref('mihomo')
    const responses: ReturnType<typeof deferred<Response>>[] = []
    const fixture = await mountSetup(() => useDraftPreview(() => draft.value, () => identity.value, () => target.value), () => {
      const response = deferred<Response>(); responses.push(response); return response.promise
    })
    cleanup = fixture.dispose
    vi.useFakeTimers()
    draft.value = { ...blankGroup(), name: 'First draft' }
    await vi.advanceTimersByTimeAsync(300)
    draft.value.name = 'New input'; identity.value = { id: 'group-2', revision: 9 }; target.value = 'surge'
    await vi.advanceTimersByTimeAsync(300)
    expect(responses).toHaveLength(2)
    responses[1]!.resolve(json(previewData('Newest')))
    await vi.advanceTimersByTimeAsync(0)
    expect(fixture.value.result.value?.members[0]?.display_name).toBe('Newest')
    responses[0]!.resolve(json(previewData('Late old draft')))
    await vi.advanceTimersByTimeAsync(0)
    expect(fixture.value.result.value?.members[0]?.display_name).toBe('Newest')
    draft.value.name = 'Closing draft'
    await vi.advanceTimersByTimeAsync(300)
    draft.value = null
    responses[2]!.resolve(json(previewData('Closed')))
    await vi.advanceTimersByTimeAsync(0)
    expect(fixture.value.result.value).toBeNull()
    draft.value = { ...blankGroup(), name: 'Old session draft' }
    await vi.advanceTimersByTimeAsync(300)
    await fixture.session.probe()
    responses[3]!.resolve(json(previewData('Previous session')))
    await vi.advanceTimersByTimeAsync(0)
    expect(fixture.value.result.value).toBeNull()
  })
})
