import { describe, expect, it } from 'vitest'
import { useGroupDraft, getSourceKey } from './useGroupDraft'
import type { PolicyGroup, MemberSource } from './policyTypes'

describe('useGroupDraft Composable', () => {
  const sampleGroup: PolicyGroup = {
    id: 'grp-test',
    name: 'Proxy Group',
    group_type: 'select',
    position: 2,
    empty_fallback_pass: true,
    inherit_global_filter: false,
    revision: 3,
    sources: [
      { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
      { operation: 'add', kind: 'group_ref', position: 1, target_group_id: 'grp-sub' },
    ],
  }

  it('initializes draft from PolicyGroup and tracks clean dirty state', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    expect(draft.name.value).toBe('Proxy Group')
    expect(draft.groupType.value).toBe('select')
    expect(draft.position.value).toBe(2)
    expect(draft.buildSavePayload()).not.toHaveProperty('emptyFallbackPass')
    expect(draft.inheritGlobalFilter.value).toBe(false)
    expect(draft.expectedRevision.value).toBe(3)
    expect(draft.sources.value).toHaveLength(2)
    expect(draft.isDirty.value).toBe(false)
    expect(draft.hasInvalidFilterSources.value).toBe(false)
  })

  it('becomes dirty when name or group attributes change', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    draft.name.value = 'Renamed Group'
    expect(draft.isDirty.value).toBe(true)

    draft.name.value = 'Proxy Group'
    expect(draft.isDirty.value).toBe(false)

    draft.inheritGlobalFilter.value = true
    expect(draft.isDirty.value).toBe(true)
  })

  it('protects a draft changed only in an optional filter constraint', () => {
    const draft = useGroupDraft()
    const source: MemberSource = {
      operation: 'add', kind: 'filter', position: 0,
      filter_spec: { conditions: [{ field: 'probe_latency_ms', op: 'lte', value: '150', probe_kind: 'baseline', freshness_seconds: 60 }] },
    }
    draft.initDraft({ ...sampleGroup, sources: [source] })
    const condition = draft.sources.value[0].filter_spec!.conditions[0]
    condition.freshness_seconds = 300
    expect(draft.isDirty.value).toBe(true)
    expect(source.filter_spec!.conditions[0].freshness_seconds).toBe(60)
    expect(draft.buildSavePayload().sources[0].filter_spec!.conditions[0].freshness_seconds).toBe(300)
    condition.freshness_seconds = 60
    expect(draft.isDirty.value).toBe(false)
  })

  it('initializes URL-Test settings, tracks edits, and serializes defaults and explicit zero', () => {
    const draft = useGroupDraft()
    draft.initDraft({
      ...sampleGroup,
      group_type: 'urltest',
      urltest_interval: 45,
      urltest_tolerance: 0,
    })

    expect(draft.urltestInterval.value).toBe(45)
    expect(draft.urltestTolerance.value).toBe(0)
    expect(draft.isDirty.value).toBe(false)

    draft.urltestInterval.value = 60
    expect(draft.isDirty.value).toBe(true)
    expect(draft.checkDraftValidity()).toBe(true)
    expect(draft.buildSavePayload()).toMatchObject({ urltest_interval: 60, urltest_tolerance: 0 })

    draft.urltestInterval.value = ''
    draft.urltestTolerance.value = ''
    expect(draft.checkDraftValidity()).toBe(true)
    expect(draft.buildSavePayload()).toMatchObject({ urltest_interval: 300, urltest_tolerance: 50 })
  })

  it('keeps explicit zero interval when reopening a URL-Test group', () => {
    const draft = useGroupDraft()
    draft.initDraft({ ...sampleGroup, group_type: 'urltest', urltest_interval: 0, urltest_tolerance: 0 })
    expect(draft.urltestInterval.value).toBe(0)
    expect(draft.buildSavePayload()).toMatchObject({ urltest_interval: 0, urltest_tolerance: 0 })
    expect(draft.isDirty.value).toBe(false)
  })

  it('omits URL-Test settings after switching to a different group type', () => {
    const draft = useGroupDraft()
    draft.initDraft({ ...sampleGroup, group_type: 'urltest', urltest_interval: 30, urltest_tolerance: 10 })
    draft.groupType.value = 'select'

    expect(draft.buildSavePayload()).not.toHaveProperty('urltest_interval')
    expect(draft.buildSavePayload()).not.toHaveProperty('urltest_tolerance')
  })

  it('rejects out-of-range or fractional URL-Test settings', () => {
    const draft = useGroupDraft()
    draft.initDraft({ ...sampleGroup, group_type: 'urltest' })

    draft.urltestInterval.value = 86401
    expect(draft.checkDraftValidity()).toBe(false)
    draft.urltestInterval.value = 300
    draft.urltestTolerance.value = 1.5
    expect(draft.checkDraftValidity()).toBe(false)
  })

  it('handles source pipeline manipulation with normalized positions', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    // Add source
    draft.addSource({
      operation: 'remove',
      kind: 'regex',
      position: 2,
      pattern: '.*(过期|官网).*',
    })
    expect(draft.sources.value).toHaveLength(3)
    expect(draft.sources.value[2].position).toBe(2)
    expect(draft.isDirty.value).toBe(true)

    // Move source up
    draft.moveSourceUp(2)
    expect(draft.sources.value[1].pattern).toBe('.*(过期|官网).*')
    expect(draft.sources.value[1].position).toBe(1)
    expect(draft.sources.value[2].target_group_id).toBe('grp-sub')
    expect(draft.sources.value[2].position).toBe(2)

    // Toggle operation
    draft.toggleSourceOp(1)
    expect(draft.sources.value[1].operation).toBe('add')

    // Remove source
    draft.removeSource(0)
    expect(draft.sources.value).toHaveLength(2)
    expect(draft.sources.value[0].position).toBe(0)
    expect(draft.sources.value[1].position).toBe(1)
  })

  it('tracks invalid filter sources and blocks save payload validity', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    draft.addFilterSource('add')
    const filterSource = draft.sources.value[draft.sources.value.length - 1]
    const key = getSourceKey(filterSource)

    expect(draft.checkDraftValidity()).toBe(true)

    draft.setFilterInvalid(key, true)
    expect(draft.hasInvalidFilterSources.value).toBe(true)
    expect(draft.checkDraftValidity()).toBe(false)
    expect(draft.formError.value).toContain('未完成或无效')

    draft.setFilterInvalid(key, false)
    expect(draft.hasInvalidFilterSources.value).toBe(false)
    expect(draft.checkDraftValidity()).toBe(true)
  })

  it('manages 409 conflict and updates CAS expected_revision', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    draft.conflictError.value = { currentRevision: 5, message: 'Server updated to v5' }
    draft.resolveConflictKeepDraft(5)

    expect(draft.expectedRevision.value).toBe(5)
    expect(draft.conflictError.value).toBeNull()
  })

  it('builds atomic save payload with full sources and expected_revision', () => {
    const draft = useGroupDraft()
    draft.initDraft(sampleGroup)

    draft.name.value = 'Updated Proxy'
    const payload = draft.buildSavePayload()

    expect(payload).toEqual({
      name: 'Updated Proxy',
      type: 'select',
      position: 2,
      inheritGlobalFilter: false,
      expectedRevision: 3,
      sources: [
        { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
        { operation: 'add', kind: 'group_ref', position: 1, target_group_id: 'grp-sub' },
      ],
    })
  })
})
