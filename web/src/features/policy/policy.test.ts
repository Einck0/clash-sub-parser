import { afterEach, describe, expect, it, vi, beforeEach } from 'vitest'
import {
  ALL_GROUP_TYPES,
  MODERN_RULE_CAPABILITY_MATRIX,
  groupTypeLabel,
  groupTypeSupportedTargets,
  groupTypeTone,
  ruleActionLabel,
  ruleActionTone,
  validateEdgeInput,
  validateConditionInput,
  type PolicyGroup,
} from './policyTypes'
import { effectScope } from 'vue'
import { usePolicy } from './usePolicy'
import { api, ApiError } from '../../api/client'

describe('Feature A reload and PCRE contract', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('keeps PCRE lookahead editable without JS regex rewriting', () => {
    for (const op of ['regex', 'not_regex'] as const) {
      expect(validateConditionInput({ field: 'display_name', op, value: '去掉x5(?![\\\\d.])|Eeox|einck' })).toBeNull()
    }
  })

  it('reload validates only after successful latest revision loads and rejects late old result', async () => {
    let resolveOld!: (v: any) => void
    const post = vi.spyOn(api, 'post').mockImplementationOnce(() => new Promise((resolve) => { resolveOld = resolve }))
      .mockResolvedValueOnce({ valid: true, revision_id: 'new', issues: [] })
    vi.spyOn(api, 'get').mockImplementation(async (path) => path.endsWith('/groups')
      ? { items: [], total: 0 }
      : { spec: { conditions: [] } })
    const policy = usePolicy()
    const old = policy.validateGraph()
    await policy.reload()
    expect(post).toHaveBeenCalledTimes(2)
    expect(policy.validationResult.value?.revision_id).toBe('new')
    resolveOld({ valid: false, revision_id: 'old', issues: [] })
    await old
    expect(policy.validationResult.value?.valid).toBe(true)
    expect(policy.validationResult.value?.revision_id).toBe('new')
  })

  it('failed load does not validate; retry reload recovers', async () => {
    const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('read failure'))
    const post = vi.spyOn(api, 'post').mockResolvedValue({ valid: true, revision_id: 'latest' })
    const policy = usePolicy()
    await policy.reload()
    expect(post).not.toHaveBeenCalled()
    expect(policy.error.value).toBe('read failure')
    expect(policy.validationState.value).toBe('incomplete')
    get.mockImplementation(async (path) => path.endsWith('/groups') ? { items: [], total: 0 } : { spec: { conditions: [] } })
    await policy.reload()
    expect(policy.validationState.value).toBe('success')
  })

  it.each(['list', 'global-filter', 'topology'] as const)('keeps the acknowledged group and reports sync failure when the %s read fails after saving', async failedStage => {
    const saved: PolicyGroup = {
      id: 'saved-group', name: 'Saved name', group_type: 'select', revision: 4,
      sources: [{ kind: 'typed_builtin', operation: 'add', builtin_name: 'DIRECT', position: 0 }],
    }
    const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
    const post = vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    let fail = true
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      const stage = !path.endsWith('/groups') ? 'global-filter' : options?.params?.page_size === 100 ? 'topology' : 'list'
      if (fail && stage === failedStage) throw new Error(`${stage} read unavailable`)
      return stage === 'global-filter' ? { spec: { conditions: [] } } : { items: [saved], total: 1 }
    })
    const policy = usePolicy()
    policy.groups.value = [{ ...saved, name: 'Old name', revision: 3, sources: [] }]
    policy.allTopologyGroups.value = [...policy.groups.value]
    policy.topologyStatus.value = 'ready'

    await expect(policy.updateGroup(saved.id, { name: saved.name, expected_revision: 3, sources: saved.sources })).resolves.toEqual(saved)
    expect(policy.groups.value).toEqual([saved])
    expect(policy.allTopologyGroups.value).toEqual([saved])
    expect(policy.groupWriteSyncNotice.value).toContain('策略组已保存')
    expect(policy.groupWriteSyncNotice.value).toContain(`${failedStage} read unavailable`)
    expect(policy.topologyStatus.value).not.toBe('ready')
    expect(policy.isTopologyStale.value).toBe(true)
    expect(policy.saving.value).toBe(false)
    expect(policy.groupWriteSyncPending.value).toBe(true)
    await expect(policy.updateGroup(saved.id, { name: 'Do not replay' })).rejects.toThrow()
    expect(post).not.toHaveBeenCalled()
    expect(put).toHaveBeenCalledOnce()

    fail = false
    expect(await policy.reload()).toBe(true)
    expect(policy.groupWriteSyncPending.value).toBe(false)
    expect(policy.groupWriteSyncNotice.value).toBe('')
    expect(policy.topologyStatus.value).toBe('ready')
    expect(policy.isTopologyStale.value).toBe(false)
    expect(put).toHaveBeenCalledOnce()
    expect(post).toHaveBeenCalledOnce()
    expect(post.mock.calls[0][0]).toBe('/api/v1/policies/validate')
  })

  it('retains a successful create and retries only reads after its topology refresh fails', async () => {
    const created: PolicyGroup = { id: 'created-group', name: 'Created once', group_type: 'select', revision: 1, sources: [] }
    const post = vi.spyOn(api, 'post').mockImplementation(async path => path.endsWith('/groups') ? created : { valid: true })
    let fail = true
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (!path.endsWith('/groups')) return { spec: { conditions: [] } }
      if (fail && options?.params?.page_size === 100) throw new Error('topology read unavailable')
      return { items: [created], total: 1 }
    })
    const policy = usePolicy()
    await expect(policy.createGroup({ name: created.name, group_type: 'select' })).resolves.toEqual(created)
    expect(policy.allTopologyGroups.value).toEqual([created])
    expect(policy.groupWriteSyncNotice.value).toContain('策略组已保存')
    expect(policy.topologyStatus.value).toBe('error')
    await expect(policy.createGroup({ name: created.name, group_type: 'select' })).rejects.toThrow()
    expect(post.mock.calls.filter(([path]) => path === '/api/v1/policies/groups')).toHaveLength(1)
    fail = false
    await policy.reload()
    expect(policy.groupWriteSyncNotice.value).toBe('')
    expect(post.mock.calls.filter(([path]) => path === '/api/v1/policies/groups')).toHaveLength(1)
  })

  it('does not let an already pending topology read overwrite a confirmed update after its list refresh fails', async () => {
    const old: PolicyGroup = { id: 'g', name: 'Old', group_type: 'select', revision: 1, sources: [] }
    const saved = { ...old, name: 'Saved', revision: 2 }
    let finish!: (value: unknown) => void
    const get = vi.spyOn(api, 'get').mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      .mockRejectedValue(new Error('list read unavailable'))
    vi.spyOn(api, 'put').mockResolvedValue(saved)
    const policy = usePolicy()
    policy.allTopologyGroups.value = [old]
    const pending = policy.loadAllTopologyGroups(true)
    await policy.updateGroup(old.id, { name: saved.name, expected_revision: 1 })
    expect(get.mock.calls[0][1]?.signal?.aborted).toBe(true)
    finish({ items: [old], total: 1 })
    await pending
    expect(policy.allTopologyGroups.value).toEqual([saved])
    expect(policy.topologyStatus.value).not.toBe('ready')
    expect(policy.groupWriteSyncNotice.value).toContain('list read unavailable')
  })

  it('keeps a confirmed write pending when a newer failed list read supersedes its reload', async () => {
    const saved: PolicyGroup = { id: 'g', name: 'Saved', group_type: 'select', revision: 2, sources: [] }
    const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
    const post = vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    let finish!: (value: unknown) => void
    const get = vi.spyOn(api, 'get')
      .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      .mockRejectedValueOnce(new Error('Latest list failed'))
      .mockImplementation(async path => path.endsWith('/groups') ? { items: [saved], total: 1 } : { spec: { conditions: [] } })
    const policy = usePolicy()
    const saving = policy.updateGroup(saved.id, { name: saved.name, expected_revision: 1 })
    await vi.waitFor(() => expect(get).toHaveBeenCalledOnce())
    expect(await policy.loadGroups()).toBe(false)
    finish({ items: [saved], total: 1 })
    await expect(saving).resolves.toEqual(saved)
    expect(policy.groupWriteSyncNotice.value).toContain('Latest list failed')
    expect(policy.groupWriteSyncPending.value).toBe(true)
    expect(post).not.toHaveBeenCalled()
    expect(await policy.reload()).toBe(true)
    expect(policy.groupWriteSyncPending.value).toBe(false)
    expect(put).toHaveBeenCalledOnce()
  })

  it('does not replay a lost PUT response as a PATCH', async () => {
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(new Error('Response lost'))
    const patch = vi.spyOn(api, 'patch').mockResolvedValue({})
    const policy = usePolicy()
    await expect(policy.updateGroup('fixture', { name: 'Changed', expected_revision: 3 })).rejects.toThrow('Response lost')
    expect(put).toHaveBeenCalledOnce()
    expect(patch).not.toHaveBeenCalled()
    expect(policy.error.value).toContain('Response lost')
    expect(policy.groupWriteSyncPending.value).toBe(false)
    expect(policy.groupWriteSyncNotice.value).toBe('')
  })

  it('failed save neither enables a flag locally nor fabricates validation', async () => {
    vi.spyOn(api, 'put').mockRejectedValue(new Error('write failure'))
    const post = vi.spyOn(api, 'post')
    const policy = usePolicy()
    policy.groups.value = [{ id: 'fixture', name: 'strict', group_type: 'select', edges: [], empty_fallback_pass: false }]
    await expect(policy.updateGroup('fixture', { inherit_global_filter: false })).rejects.toThrow('write failure')
    expect(policy.groups.value[0].inherit_global_filter).toBeUndefined()
    expect(policy.groups.value[0].empty_fallback_pass).toBe(false)
    expect(post).not.toHaveBeenCalled()
    expect(policy.validationStale.value).toBe(true)
  })
})

describe('policy types and helpers', () => {
  it('validates risk fields without conflating unknown with a score', () => {
    for (const value of ['low', 'medium', 'high', 'unknown']) {
      expect(validateConditionInput({ field: 'ip_risk_band', op: 'equals', value })).toBeNull()
      expect(validateConditionInput({ field: 'ip_risk_band', op: 'not_equals', value })).toBeNull()
    }
    for (const value of ['0', '24', '65', '100']) {
      expect(validateConditionInput({ field: 'ip_risk_score', op: 'lte', value })).toBeNull()
    }
    for (const value of ['', '-1', '101', '2.5', '01', '20%', 'unknown']) {
      expect(validateConditionInput({ field: 'ip_risk_score', op: 'lte', value })).not.toBeNull()
    }
    expect(validateConditionInput({ field: 'ip_risk_band', op: 'equals', value: 'critical' })).not.toBeNull()
    expect(validateConditionInput({ field: 'ip_risk_score', op: 'lte', value: '24', probe_kind: 'baseline' })).not.toBeNull()
  })

  it('formats group types into readable Chinese labels', () => {
    expect(groupTypeLabel('select')).toBe('手动选择 (select)')
    expect(groupTypeLabel('urltest')).toBe('自动测速 (url-test)')
    expect(groupTypeLabel('fallback')).toBe('故障转移 (fallback)')
    expect(groupTypeLabel('loadbalance')).toBe('负载均衡 (load-balance)')
  })

  it('maps group types and rule actions to accurate tones and Chinese labels', () => {
    expect(groupTypeTone('select')).toBe('primary')
    expect(groupTypeTone('urltest')).toBe('secondary')
    expect(groupTypeTone('fallback')).toBe('accent')
    expect(groupTypeTone('loadbalance')).toBe('info')

    expect(ruleActionTone('allow')).toBe('success')
    expect(ruleActionTone('reject')).toBe('error')
    expect(ruleActionTone('quarantine')).toBe('warning')

    expect(ruleActionLabel('allow')).toBe('允许')
    expect(ruleActionLabel('reject')).toBe('拒绝')
    expect(ruleActionLabel('quarantine')).toBe('隔离')
  })

  it('validates edge inputs to strictly prevent self-loops and empty targets', () => {
    // Empty target
    expect(validateEdgeInput({}, 'grp-parent')).toBe('必须指定子策略组或节点逻辑 ID')

    // Self loop
    expect(validateEdgeInput({ child_group_id: 'grp-parent' }, 'grp-parent')).toBe(
      '禁止自环：父策略组不能引用自身'
    )

    // Valid child group
    expect(validateEdgeInput({ child_group_id: 'grp-other', position: 0 }, 'grp-parent')).toBeNull()

    // Valid node target
    expect(validateEdgeInput({ node_logical_id: 'node-hk-1', position: 0 }, 'grp-parent')).toBeNull()
  })

  it('validates filter condition inputs across fields, operators and bounds', () => {
    // Missing field or op
    expect(validateConditionInput({})).toBe('必须选择字段')
    expect(validateConditionInput({ field: 'display_name' })).toBe('必须选择运算符')

    // display_name
    expect(validateConditionInput({ field: 'display_name', op: 'equals', value: 'foo' })).toBe(
      '显示名称仅支持包含、不包含、正则或不匹配正则'
    )
    expect(validateConditionInput({ field: 'display_name', op: 'contains', value: '' })).toBe(
      '显示名称值不能为空'
    )
    expect(validateConditionInput({ field: 'display_name', op: 'contains', value: 'US' })).toBeNull()

    // protocol
    expect(validateConditionInput({ field: 'protocol', op: 'contains', value: 'ss' })).toBe(
      '协议类型仅支持"等于"或"不等于"运算符'
    )
    expect(validateConditionInput({ field: 'protocol', op: 'equals', value: 'ss' })).toBeNull()
    expect(validateConditionInput({ field: 'protocol', op: 'equals', value: 'wireguard' })).toBeNull()
    expect(validateConditionInput({ field: 'protocol', op: 'equals', value: 'tuic' })).toBeNull()
    expect(validateConditionInput({ field: 'protocol', op: 'equals', value: 'ssr' })).toContain(
      '不支持的协议'
    )

    // group & rule target capability boundaries (only mihomo supports groups & rules)
    expect(groupTypeSupportedTargets('select')).toEqual(['mihomo'])
    expect(groupTypeSupportedTargets('urltest')).toEqual(['mihomo'])
    expect(groupTypeSupportedTargets('fallback')).toEqual(['mihomo'])
    expect(groupTypeSupportedTargets('loadbalance')).toEqual(['mihomo'])
    expect(ALL_GROUP_TYPES).toHaveLength(4)
    expect(MODERN_RULE_CAPABILITY_MATRIX).toHaveLength(3)
    for (const band of MODERN_RULE_CAPABILITY_MATRIX) {
      expect(band.supportedTargets).toEqual(['mihomo'])
    }

    // source_subscription_ids
    expect(validateConditionInput({ field: 'source_subscription_ids', op: 'equals', value: 'sub-1' })).toBe(
      '来源订阅仅支持"包含"或"不包含"运算符'
    )
    expect(validateConditionInput({ field: 'source_subscription_ids', op: 'contains', value: 'sub-1' })).toBeNull()

    // probe_verdict
    expect(validateConditionInput({ field: 'probe_verdict', op: 'equals', value: 'available' })).toBe(
      '探针判定条件必须指定探针类型'
    )
    for (const v of ['available', 'abnormal', 'restricted', 'unknown', 'error', 'skipped', 'stale'] as const) {
      expect(
        validateConditionInput({
          field: 'probe_verdict',
          op: 'equals',
          value: v,
          probe_kind: 'baseline',
          freshness_seconds: 3600,
        })
      ).toBeNull()
    }
    expect(
      validateConditionInput({
        field: 'probe_verdict',
        op: 'not_equals',
        value: 'error',
        probe_kind: 'baseline',
      })
    ).toBeNull()
    expect(
      validateConditionInput({
        field: 'probe_verdict',
        op: 'equals',
        value: 'invalid_verdict',
        probe_kind: 'baseline',
      })
    ).toContain('不支持的探针判定结果')

    // probe_latency_ms
    expect(
      validateConditionInput({
        field: 'probe_latency_ms',
        op: 'equals',
        value: '200',
        probe_kind: 'baseline',
      })
    ).toBe('探针延迟仅支持"小于等于"运算符')
    expect(
      validateConditionInput({
        field: 'probe_latency_ms',
        op: 'lte',
        value: 'invalid',
        probe_kind: 'baseline',
      })
    ).toBe('延迟阈值必须在 0 到 60000 ms 之间')
    expect(
      validateConditionInput({
        field: 'probe_latency_ms',
        op: 'lte',
        value: '300',
        probe_kind: 'baseline',
        freshness_seconds: 600,
      })
    ).toBeNull()

    // health_status
    expect(validateConditionInput({ field: 'health_status', op: 'contains', value: 'healthy' })).toBe(
      '节点可用性仅支持"等于"或"不等于"运算符'
    )
    expect(validateConditionInput({ field: 'health_status', op: 'equals', value: '' })).toBe(
      '健康状态值不能为空'
    )
    expect(validateConditionInput({ field: 'health_status', op: 'equals', value: 'invalid_status' })).toContain(
      '不支持的健康状态'
    )
    expect(validateConditionInput({ field: 'health_status', op: 'equals', value: 'healthy' })).toBeNull()
    expect(validateConditionInput({ field: 'health_status', op: 'not_equals', value: 'unhealthy' })).toBeNull()
    expect(validateConditionInput({ field: 'health_status', op: 'equals', value: 'unknown' })).toBeNull()
    expect(validateConditionInput({ field: 'health_status', op: 'equals', value: 'untested' })).toContain(
      '不支持的健康状态'
    )

    // exit_region
    expect(validateConditionInput({ field: 'exit_region', op: 'contains', value: 'HK' })).toBe(
      '出口地区仅支持"等于"或"不等于"运算符'
    )
    expect(validateConditionInput({ field: 'exit_region', op: 'equals', value: '' })).toBe(
      '出口地区代码不能为空'
    )
    expect(validateConditionInput({ field: 'exit_region', op: 'equals', value: 'HongKong' })).toContain(
      '2 位 ISO 3166-1 alpha-2'
    )
    expect(validateConditionInput({ field: 'exit_region', op: 'equals', value: 'HK' })).toBeNull()
    expect(validateConditionInput({ field: 'exit_region', op: 'not_equals', value: 'JP' })).toBeNull()

    // platform_verdict
    expect(validateConditionInput({ field: 'platform_verdict', op: 'contains', value: 'available' })).toBe(
      '服务判定仅支持"等于"或"不等于"运算符'
    )
    expect(validateConditionInput({ field: 'platform_verdict', op: 'equals', value: 'available' })).toBe(
      '服务判定必须指定平台类型 (ai 或 streaming)'
    )
    expect(
      validateConditionInput({
        field: 'platform_verdict',
        op: 'equals',
        probe_kind: 'ai',
        value: 'stale',
      })
    ).toContain('不支持的平台判定结果')
    expect(
      validateConditionInput({
        field: 'platform_verdict',
        op: 'equals',
        probe_kind: 'ai',
        value: 'available',
        platform: 'unsupported_ai',
      })
    ).toContain('不支持的 AI 服务平台')
    expect(
      validateConditionInput({
        field: 'platform_verdict',
        op: 'equals',
        probe_kind: 'ai',
        value: 'available',
        platform: 'openai',
      })
    ).toBeNull()
    for (const value of ['abnormal', 'skipped'] as const) {
      expect(
        validateConditionInput({
          field: 'platform_verdict',
          op: 'equals',
          probe_kind: 'ai',
          value,
          platform: 'antigravity',
        })
      ).toBeNull()
    }
    expect(
      validateConditionInput({
        field: 'platform_verdict',
        op: 'equals',
        probe_kind: 'streaming',
        value: 'restricted',
        platform: 'netflix',
      })
    ).toBeNull()
    expect(
      validateConditionInput({
        field: 'platform_verdict',
        op: 'not_equals',
        probe_kind: 'streaming',
        value: 'unknown',
      })
    ).toBeNull()
  })
})

describe('usePolicy composable', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('loads policy groups from /api/v1/policies/groups', async () => {
    const mockGroups: PolicyGroup[] = [
      {
        id: 'grp-1',
        name: 'Auto Select',
        group_type: 'urltest',
        edges: [
          { id: 'edge-1', parent_group_id: 'grp-1', node_logical_id: 'node-1', position: 0 },
        ],
      },
    ]

    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: mockGroups,
      page: 1,
      page_size: 50,
      total: 1,
    })

    const { groups, loading, loadGroups } = usePolicy()
    await loadGroups()

    expect(loading.value).toBe(false)
    expect(groups.value).toHaveLength(1)
    expect(groups.value[0].name).toBe('Auto Select')
    expect(groups.value[0].edges).toHaveLength(1)
  })

  it('serializes URL-Test settings for create and update while omitting them for other groups', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({ id: 'urltest', name: 'Auto', group_type: 'urltest', sources: [] })
    vi.spyOn(api, 'get').mockImplementation(async (path) => path.endsWith('/groups') ? { items: [], total: 0 } : { spec: { conditions: [] } })
    const policy = usePolicy()

    await policy.createGroup({ name: 'Auto', group_type: 'urltest', urltest_interval: 120, urltest_tolerance: 0, sources: [] })
    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/groups', expect.objectContaining({
      urltest_interval: 120,
      urltest_tolerance: 0,
    }))

    const putSpy = vi.spyOn(api, 'put').mockResolvedValue({ id: 'urltest', name: 'Auto', group_type: 'select', sources: [] })
    await policy.updateGroup('urltest', { urltest_interval: 0, urltest_tolerance: 0 })
    expect(putSpy).toHaveBeenLastCalledWith('/api/v1/policies/groups/urltest', { urltest_interval: 0, urltest_tolerance: 0 })
    await policy.updateGroup('urltest', { group_type: 'urltest', name: 'renamed' })
    expect(putSpy).toHaveBeenLastCalledWith('/api/v1/policies/groups/urltest', { group_type: 'urltest', name: 'renamed' })
    await policy.updateGroup('urltest', { group_type: 'select', sources: [] })
    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/groups/urltest', expect.not.objectContaining({
      urltest_interval: expect.anything(),
      urltest_tolerance: expect.anything(),
    }))
  })

  it('serializes URL-Test defaults when settings are unset', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({ id: 'urltest', name: 'Auto', group_type: 'urltest', sources: [] })
    vi.spyOn(api, 'get').mockImplementation(async (path) => path.endsWith('/groups') ? { items: [], total: 0 } : { spec: { conditions: [] } })
    const policy = usePolicy()

    await policy.createGroup({ name: 'Auto', group_type: 'urltest', sources: [] })
    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/groups', expect.objectContaining({
      urltest_interval: 300,
      urltest_tolerance: 50,
    }))
  })

  it('creates a new policy group via POST /api/v1/policies/groups', async () => {
    const mockCreated: PolicyGroup = {
      id: 'grp-new',
      name: 'Proxy Fallback',
      group_type: 'fallback',
      edges: [],
    }

    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce(mockCreated)
    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: [mockCreated],
      page: 1,
      page_size: 50,
      total: 1,
    })

    const { createGroup } = usePolicy()
    const result = await createGroup({ name: 'Proxy Fallback', group_type: 'fallback' })

    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/groups', {
      inherit_global_filter: true,
      name: 'Proxy Fallback',
      group_type: 'fallback',
      sources: [],
    })
    expect(result.id).toBe('grp-new')
  })

  it('deletes a policy group via DELETE /api/v1/policies/groups/{id}', async () => {
    const deleteSpy = vi.spyOn(api, 'delete').mockResolvedValueOnce(undefined)

    const { groups, deleteGroup } = usePolicy()
    groups.value = [
      { id: 'grp-del', name: 'To Delete', group_type: 'select', edges: [] },
    ]

    await deleteGroup('grp-del')
    expect(deleteSpy).toHaveBeenCalledWith('/api/v1/policies/groups/grp-del')
    expect(groups.value).toHaveLength(0)
  })

  it('reload loads groups and global filter without fetching /api/v1/policies/rules', async () => {
    const getSpy = vi.spyOn(api, 'get').mockImplementation(async (path) => {
      if (path.endsWith('/groups')) return { items: [], total: 0 }
      if (path.endsWith('/global-node-filter')) return { spec: { conditions: [] } }
      return {}
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, revision_id: 'latest' })

    const policy = usePolicy()
    await policy.reload()

    const calledUrls = getSpy.mock.calls.map(([url]) => url)
    expect(calledUrls.some((u) => u.includes('/policies/rules'))).toBe(false)
    expect(calledUrls.some((u) => u.includes('/policies/groups'))).toBe(true)
    expect(calledUrls.some((u) => u.includes('/policies/global-node-filter'))).toBe(true)
  })

  it('validates persisted backend graph topology via POST /api/v1/policies/validate without client payload', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
      valid: true,
      errors: [],
    })

    const { validateGraph, validationResult } = usePolicy()
    const result = await validateGraph()

    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/validate', undefined, expect.objectContaining({ signal: expect.any(Object) }))
    expect(result.valid).toBe(true)
    expect(validationResult.value?.valid).toBe(true)
  })

  it('loads and updates global node filter via /api/v1/policies/global-node-filter', async () => {
    const mockGlobal = {
      spec: {
        conditions: [
          { field: 'protocol' as const, op: 'equals' as const, value: 'ss' },
        ],
      },
      updated_at: '2026-09-25T10:00:00Z',
    }

    vi.spyOn(api, 'get').mockResolvedValueOnce(mockGlobal)
    const putSpy = vi.spyOn(api, 'put').mockResolvedValueOnce(mockGlobal)

    const { globalFilter, loadGlobalFilter, updateGlobalFilter } = usePolicy()
    await loadGlobalFilter()

    expect(globalFilter.value?.spec.conditions).toHaveLength(1)
    expect(globalFilter.value?.spec.conditions[0].value).toBe('ss')

    const updated = await updateGlobalFilter({
      conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }],
    })
    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/global-node-filter', {
      spec: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] },
    })
    expect(updated.spec.conditions).toHaveLength(1)
  })

  it('loadGlobalFilter surfaces 401, 403, and 500 errors and does not swallow them as empty filter', async () => {
    vi.spyOn(api, 'get').mockRejectedValueOnce(new ApiError(403, 'forbidden', 'Access denied to global filter'))

    const { globalFilter, error, loadGlobalFilter } = usePolicy()
    const res = await loadGlobalFilter()

    expect(res).toBeNull()
    expect(globalFilter.value).toBeNull()
    expect(error.value).toBe('Access denied to global filter')
  })

  it('loadGlobalFilter treats 404 as unconfigured filter without surfacing an error', async () => {
    vi.spyOn(api, 'get').mockRejectedValueOnce(new ApiError(404, 'not_found', 'No global filter configured'))

    const { globalFilter, error, loadGlobalFilter } = usePolicy()
    const res = await loadGlobalFilter()

    expect(res).toBeNull()
    expect(globalFilter.value).toBeNull()
    expect(error.value).toBe('')
  })

  it('updateGlobalFilter with empty conditions explicitly clears global filter', async () => {
    const putSpy = vi.spyOn(api, 'put').mockResolvedValueOnce({
      spec: { conditions: [] },
      updated_at: '2026-09-25T11:00:00Z',
    })

    const { updateGlobalFilter } = usePolicy()
    const res = await updateGlobalFilter({ conditions: [] })

    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/global-node-filter', {
      spec: { conditions: [] },
    })
    expect(res.spec.conditions).toHaveLength(0)
  })

  it('distinguishes omitted, explicitly cleared, and populated sources on update', async () => {
    const put = vi.spyOn(api, 'put').mockResolvedValue({ id: 'grp-test', name: 'Test Group', group_type: 'select', sources: [] })
    vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    const { updateGroup } = usePolicy()
    const path = '/api/v1/policies/groups/grp-test'
    await updateGroup('grp-test', { name: ' Renamed Group ' })
    expect(put).toHaveBeenLastCalledWith(path, { name: 'Renamed Group' })
    await updateGroup('grp-test', { sources: [] })
    expect(put).toHaveBeenLastCalledWith(path, { sources: [] })
    const source = {
      operation: 'add' as const, kind: 'filter' as const, position: 9,
      filter_spec: { conditions: [{ field: 'display_name' as const, op: 'contains' as const, value: 'premium' }] },
    }
    await updateGroup('grp-test', { sources: [source] })
    expect(put).toHaveBeenLastCalledWith(path, { sources: [{ ...source, position: 0 }] })
    expect(source.position).toBe(9)
  })

  it('validates filter condition inputs against matrix bounds', () => {
    // Valid display_name
    expect(validateConditionInput({ field: 'display_name', op: 'contains', value: 'hk' })).toBeNull()
    expect(validateConditionInput({ field: 'display_name', op: 'equals', value: 'hk' })).toContain('仅支持包含')
    expect(validateConditionInput({ field: 'display_name', op: 'contains', value: '' })).toContain('不能为空')

    // Valid protocol
    expect(validateConditionInput({ field: 'protocol', op: 'equals', value: 'ss' })).toBeNull()
    expect(validateConditionInput({ field: 'protocol', op: 'contains', value: 'ss' })).toContain('仅支持"等于"')

    // Valid source_subscription_ids
    expect(validateConditionInput({ field: 'source_subscription_ids', op: 'contains', value: 'sub-1' })).toBeNull()

    // Probe verdict requires probe_kind
    expect(validateConditionInput({ field: 'probe_verdict', op: 'equals', value: 'available' })).toContain('必须指定探针类型')
    expect(validateConditionInput({ field: 'probe_verdict', op: 'equals', probe_kind: 'baseline', value: 'available' })).toBeNull()

    // Probe latency requires lte and bounds
    expect(validateConditionInput({ field: 'probe_latency_ms', op: 'equals', probe_kind: 'baseline', value: '200' })).toContain('仅支持"小于等于"')
    expect(validateConditionInput({ field: 'probe_latency_ms', op: 'lte', probe_kind: 'baseline', value: '-10' })).toContain('0 到 60000')
    expect(validateConditionInput({ field: 'probe_latency_ms', op: 'lte', probe_kind: 'baseline', value: '200', freshness_seconds: 700000 })).toContain('1 秒到 604800 秒')
    expect(validateConditionInput({ field: 'probe_latency_ms', op: 'lte', probe_kind: 'baseline', value: '200', freshness_seconds: 3600 })).toBeNull()
  })

  it('safely encodes special characters in group write and delete URLs', async () => {
    const putSpy = vi.spyOn(api, 'put').mockResolvedValue({
      id: 'group/special & test',
      name: 'Special Group',
      group_type: 'select',
      edges: [],
    })
    const deleteSpy = vi.spyOn(api, 'delete').mockResolvedValue(undefined)
    vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    const { updateGroup, deleteGroup } = usePolicy()
    await updateGroup('group/special & test', { name: 'Renamed', sources: [] })
    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/groups/group%2Fspecial%20%26%20test', {
      name: 'Renamed', sources: [],
    })

    // deleteGroup
    await deleteGroup('group/special & test')
    expect(deleteSpy).toHaveBeenCalledWith('/api/v1/policies/groups/group%2Fspecial%20%26%20test')
  })

  it('successful group creation triggers reload and autovalidation of latest revision', async () => {
    const postSpy = vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/groups') {
        return {
          id: 'grp-new-1',
          name: 'New Group',
          group_type: 'select',
          revision: 1,
        }
      }
      if (path === '/api/v1/policies/validate') {
        return {
          valid: true,
          revision_id: 'rev-latest-99',
          errors: [],
          issues: [],
        }
      }
      return {}
    })
    vi.spyOn(api, 'get').mockImplementation(async (path) => {
      if (path.endsWith('/groups')) return { items: [], total: 0 }
      if (path.endsWith('/global-node-filter')) return { spec: { conditions: [] } }
      return {}
    })

    const { createGroup, latestRevisionId, validationResult, validationState } = usePolicy()

    const created = await createGroup({
      name: 'New Group',
      group_type: 'select',
    })

    expect(created.id).toBe('grp-new-1')
    expect(latestRevisionId.value).toBe('rev-latest-99')
    expect(postSpy).toHaveBeenCalledWith('/api/v1/policies/validate', undefined, expect.objectContaining({ signal: expect.any(Object) }))
    expect(validationResult.value?.valid).toBe(true)
    expect(validationState.value).toBe('success')
  })

  it('save failure does not fake valid or trigger invalid state transition', async () => {
    vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('Network error on save'))

    const { createGroup, validationResult, validationState, error } = usePolicy()

    await expect(
      createGroup({
        name: 'Bad Group',
        group_type: 'select',
      })
    ).rejects.toThrow('Network error on save')

    // validationResult must NOT be fake-set to valid
    expect(validationResult.value).toBeNull()
    expect(validationState.value).toBe('idle')
    expect(error.value).toBe('Network error on save')
  })

  it('discards late responses via sequence guard and revision mismatch guard', async () => {
    let resolveFirst: (v: any) => void
    const firstPromise = new Promise((r) => {
      resolveFirst = r
    })

    const postSpy = vi.spyOn(api, 'post')
      .mockImplementationOnce(() => firstPromise as any)
      .mockResolvedValueOnce({
        valid: true,
        revision_id: 'rev-2',
        issues: [],
      })

    const { validateGraph, validationResult, latestRevisionId, validationStale } = usePolicy()
    latestRevisionId.value = 'rev-2'

    // First validation starts (slow)
    const call1 = validateGraph()

    // Second validation starts (fast, rev-2)
    const call2 = validateGraph()
    await call2

    expect(validationResult.value?.revision_id).toBe('rev-2')
    expect(validationResult.value?.valid).toBe(true)

    // Now resolve first validation with old rev-1 and errors
    resolveFirst!({
      valid: false,
      revision_id: 'rev-1',
      errors: ['Old error from rev-1'],
    })
    await call1

    // validationResult must NOT be overwritten by the delayed stale response
    expect(validationResult.value?.revision_id).toBe('rev-2')
    expect(validationResult.value?.valid).toBe(true)
  })

  it('transitions to incomplete on server error and recovers on retry', async () => {
    vi.spyOn(api, 'post')
      .mockRejectedValueOnce(new ApiError(500, 'internal_error', 'Database deadlock'))
      .mockResolvedValueOnce({
        valid: true,
        revision_id: 'rev-recovered',
        issues: [],
      })

    const { validateGraph, validationResult, validationState, validationError } = usePolicy()

    // First call fails with 500
    const res1 = await validateGraph()
    expect(res1.valid).toBe(false)
    expect(validationState.value).toBe('incomplete')
    expect(validationError.value).toContain('Database deadlock')

    // Retry succeeds
    const res2 = await validateGraph()
    expect(res2.valid).toBe(true)
    expect(validationState.value).toBe('success')
    expect(validationResult.value?.valid).toBe(true)
  })

  it('abortValidation safely cancels active in-flight request', async () => {
    const { validateGraph, abortValidation, validating } = usePolicy()

    let signalAborted = false
    vi.spyOn(api, 'post').mockImplementationOnce(async (_path: string, _body: any, opts: any) => {
      opts?.signal?.addEventListener('abort', () => {
        signalAborted = true
      })
      await new Promise((r) => setTimeout(r, 50))
      return { valid: true }
    })

    const pending = validateGraph()
    expect(validating.value).toBe(true)

    abortValidation()
    expect(signalAborted).toBe(true)
    await pending
  })
})

describe('Policy group order reconciliation', () => {
  afterEach(() => vi.restoreAllMocks())

  const first: PolicyGroup = { id: 'one', name: 'First', group_type: 'select', position: 10, revision: 3 }
  const second: PolicyGroup = { id: 'two', name: 'Second', group_type: 'select', position: 20, revision: 5 }
  const moved = { ...first, position: 20, revision: 4 }
  const swapped = { ...second, position: 10, revision: 6 }
  function setup() {
    const policy = usePolicy()
    policy.groups.value = [first, second]
    policy.allTopologyGroups.value = [first, second]
    const patch = vi.spyOn(api, 'patch').mockResolvedValue({})
    const get = vi.spyOn(api, 'get').mockRejectedValue(new Error('Unexpected read'))
    return { policy, patch, get }
  }

  it('stops after a lost first response and reads back the committed revision without replay', async () => {
    const { policy, patch, get } = setup()
    patch.mockRejectedValueOnce(new Error('Lost response'))
    get.mockResolvedValueOnce({ items: [moved, second], total: 2 })
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    expect(patch).toHaveBeenCalledTimes(1)
    expect(patch).toHaveBeenCalledWith('/api/v1/policies/groups/one', { position: 20, expected_revision: 3 })
    expect(get).toHaveBeenCalledWith('/api/v1/policies/groups', expect.objectContaining({
      params: { page: 1, page_size: 100 },
      signal: expect.any(AbortSignal),
    }))
    expect(policy.groups.value[0]).toMatchObject(moved)
    expect(policy.allTopologyGroups.value[0]).toMatchObject(moved)
    expect(policy.orderWarning.value).toBe(true)
    expect(policy.orderReadRequired.value).toBe(false)
    expect(policy.validationStale.value).toBe(true)
  })

  it('does not unlock writes from a snapshot older than the second CAS conflict', async () => {
    const { policy, patch, get } = setup()
    patch.mockResolvedValueOnce(moved).mockRejectedValueOnce(
      new ApiError(409, 'revision_conflict', 'Version changed', undefined, { current_revision: 9 })
    )
    get.mockResolvedValueOnce({ items: [moved, second], total: 2 })
      .mockResolvedValueOnce({ items: [{ ...swapped, revision: 9 }, moved], total: 2 })
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    expect(policy.orderReadRequired.value).toBe(true)
    expect(await policy.retryOrderRead()).toBe(true)
    expect(policy.groups.value[0].revision).toBe(9)
    expect(patch).toHaveBeenCalledTimes(2)
  })

  it('keeps writes locked when positions go backwards at a page boundary', async () => {
    const { policy, get } = setup()
    get.mockResolvedValueOnce({ items: [moved], total: 2 })
      .mockResolvedValueOnce({ items: [swapped], total: 2 })
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    expect(policy.orderReadRequired.value).toBe(true)
    expect(policy.topologyStatus.value).toBe('error')
    expect(policy.groups.value).toEqual([first, second])
  })

  it('holds a synchronous lock through both writes and the final read', async () => {
    const { policy, patch, get } = setup()
    let finishFirst!: () => void
    let finishRead!: () => void
    patch.mockImplementationOnce(() => new Promise(resolve => { finishFirst = () => resolve(moved) }))
    get.mockImplementationOnce(() => new Promise(resolve => {
      finishRead = () => resolve({ items: [swapped, moved], total: 2 })
    }))
    const move = policy.moveGroup(first.id, 'down')
    expect(policy.saving.value).toBe(true)
    expect(await policy.moveGroup(second.id, 'up')).toBe(false)
    expect(patch).toHaveBeenCalledTimes(1)
    expect(get).not.toHaveBeenCalled()
    finishFirst()
    await vi.waitFor(() => expect(get).toHaveBeenCalledOnce())
    expect(patch).toHaveBeenNthCalledWith(2, '/api/v1/policies/groups/two', { position: 10, expected_revision: 5 })
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    expect(await policy.retryOrderRead()).toBe(false)
    expect(policy.saving.value).toBe(true)
    finishRead()
    expect(await move).toBe(true)
    expect(policy.saving.value).toBe(false)
    expect(policy.orderWarning.value).toBe(false)
    expect(policy.groups.value.map(group => [group.id, group.revision])).toEqual([['two', 6], ['one', 4]])
    expect(patch).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenCalledOnce()
  })

  it('blocks group writes after failed or stale readback and recovers only by reading', async () => {
    const { policy, patch, get } = setup()
    const put = vi.spyOn(api, 'put').mockResolvedValue({})
    const remove = vi.spyOn(api, 'delete').mockResolvedValue({})
    get.mockRejectedValueOnce(new Error('Read failed'))
      .mockResolvedValueOnce({ items: [first, second], total: 2 })
      .mockResolvedValueOnce({ items: [swapped, moved], total: 2 })
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    expect(policy.orderReadRequired.value).toBe(true)
    expect(policy.orderWarning.value).toBe(true)
    expect(await policy.moveGroup(first.id, 'down')).toBe(false)
    await expect(policy.updateGroup(first.id, { name: 'Unsafe' })).rejects.toThrow()
    await expect(policy.deleteGroup(second.id)).rejects.toThrow()
    expect(put).not.toHaveBeenCalled()
    expect(remove).not.toHaveBeenCalled()
    expect(await policy.retryOrderRead()).toBe(false)
    expect(policy.orderReadRequired.value).toBe(true)
    expect(await policy.retryOrderRead()).toBe(true)
    expect(policy.orderReadRequired.value).toBe(false)
    expect(policy.orderWarning.value).toBe(true)
    expect(get).toHaveBeenCalledTimes(3)
    expect(patch).toHaveBeenCalledTimes(2)
  })
})

describe('Policy server-side pagination, search race conditions, and topology decoupling', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('moves to the last valid page after the last item on a page disappears', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValueOnce({ items: [], page: 2, page_size: 1, total: 1 })
      .mockResolvedValueOnce({ items: [{ id: 'remaining', name: 'First', group_type: 'select', edges: [] }], page: 1, page_size: 1, total: 1 })
    const policy = usePolicy()
    expect(await policy.loadGroups(2, 1, 'First')).toBe(true)
    expect(get).toHaveBeenLastCalledWith('/api/v1/policies/groups', { params: { page: 1, page_size: 1, search: 'First' } })
    expect(policy.page.value).toBe(1)
    expect(policy.groups.value[0].id).toBe('remaining')
    expect(policy.loading.value).toBe(false)
  })

  it('never marks a truncated topology ready or validates a partial graph', async () => {
    const group = { id: 'one', name: 'First', group_type: 'select', edges: [] }
    vi.spyOn(api, 'get').mockResolvedValueOnce({ items: [group], total: 2 })
      .mockResolvedValueOnce({ spec: { conditions: [] } })
      .mockResolvedValueOnce({ items: [group], total: 2 })
      .mockResolvedValueOnce({ items: [], total: 2 })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    const policy = usePolicy()
    await policy.reload()
    expect(policy.topologyStatus.value).toBe('error')
    expect(policy.allTopologyGroups.value).toEqual([])
    expect(post).not.toHaveBeenCalled()
  })

  it('supports paginating beyond 100 groups with accurate total and bounded pages', async () => {
    const mockAllGroups: PolicyGroup[] = Array.from({ length: 120 }, (_, i) => ({
      id: `grp-${i + 1}`,
      name: `Group ${i + 1}`,
      group_type: 'select',
      edges: [],
    }))

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/policies/groups') {
        const page = Number(options?.params?.page || 1)
        const pageSize = Number(options?.params?.page_size || 50)
        const start = (page - 1) * pageSize
        const items = mockAllGroups.slice(start, start + pageSize)
        return {
          items,
          page,
          page_size: pageSize,
          total: 120,
        }
      }
      return { items: [], total: 0 }
    })

    const policy = usePolicy()

    // Page 1: 50 items
    await policy.loadGroups(1, 50)
    expect(policy.groups.value).toHaveLength(50)
    expect(policy.groups.value[0].name).toBe('Group 1')
    expect(policy.totalGroups.value).toBe(120)
    expect(policy.page.value).toBe(1)

    // Page 2: 50 items
    await policy.loadGroups(2, 50)
    expect(policy.groups.value).toHaveLength(50)
    expect(policy.groups.value[0].name).toBe('Group 51')
    expect(policy.page.value).toBe(2)

    // Page 3: 20 items (total 120)
    await policy.loadGroups(3, 50)
    expect(policy.groups.value).toHaveLength(20)
    expect(policy.groups.value[0].name).toBe('Group 101')
    expect(policy.page.value).toBe(3)
  })

  it('loadAllTopologyGroups iterates pages to retrieve entire topology independent of current page', async () => {
    const mockGroups100 = Array.from({ length: 100 }, (_, i) => ({
      id: `grp-${i + 1}`,
      name: `Group ${i + 1}`,
      group_type: 'select' as const,
      edges: [],
    }))
    const mockGroups50 = Array.from({ length: 50 }, (_, i) => ({
      id: `grp-${i + 101}`,
      name: `Group ${i + 101}`,
      group_type: 'select' as const,
      edges: [],
    }))

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/policies/groups') {
        const page = Number(options?.params?.page || 1)
        if (page === 1) {
          return { items: mockGroups100, page: 1, page_size: 100, total: 150 }
        }
        if (page === 2) {
          return { items: mockGroups50, page: 2, page_size: 100, total: 150 }
        }
        return { items: [], total: 150 }
      }
      return { items: [], total: 0 }
    })

    const policy = usePolicy()
    const all = await policy.loadAllTopologyGroups()
    expect(all).toHaveLength(150)
    expect(policy.allTopologyGroups.value).toHaveLength(150)
    expect(policy.allTopologyGroups.value[149].name).toBe('Group 150')
  })

  it('race condition protection: stale search response does not overwrite latest response', async () => {
    let resolveStale!: (val: any) => void
    const stalePromise = new Promise((resolve) => {
      resolveStale = resolve
    })

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/policies/groups') {
        const search = options?.params?.search
        if (search === 'old') {
          return await stalePromise
        }
        if (search === 'new') {
          return {
            items: [{ id: 'grp-new', name: 'New Result', group_type: 'select', edges: [] }],
            page: 1,
            page_size: 50,
            total: 1,
          }
        }
      }
      return { items: [], total: 0 }
    })

    const policy = usePolicy()

    // Dispatch slow 'old' request
    const p1 = policy.loadGroups(1, 50, 'old')

    // Dispatch fast 'new' request
    const p2 = policy.loadGroups(1, 50, 'new')
    await p2

    expect(policy.groups.value).toHaveLength(1)
    expect(policy.groups.value[0].name).toBe('New Result')

    // Now resolve the late 'old' request
    resolveStale({
      items: [{ id: 'grp-old', name: 'Old Stale Result', group_type: 'select', edges: [] }],
      page: 1,
      page_size: 50,
      total: 1,
    })
    await p1

    // New result remains intact, NOT overwritten by stale response!
    expect(policy.groups.value).toHaveLength(1)
    expect(policy.groups.value[0].name).toBe('New Result')
  })

  describe('FR-RM5 Topology Completeness, Failure Isolation & Retry', () => {
    it('only publishes full topology when all pages succeed; never falls back to current paginated page', async () => {
      const mockGroupsPage1 = Array.from({ length: 100 }, (_, i) => ({
        id: `grp-${i + 1}`,
        name: `Group ${i + 1}`,
        group_type: 'select' as const,
        edges: [],
      }))

      vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
        if (path === '/api/v1/policies/groups') {
          const page = Number(options?.params?.page || 1)
          if (page === 1) {
            return { items: mockGroupsPage1, page: 1, page_size: 100, total: 150 }
          }
          if (page === 2) {
            throw new ApiError(500, 'server_error', 'Page 2 database timeout')
          }
        }
        return { items: [], total: 0 }
      })

      const policy = usePolicy()
      policy.groups.value = [{ id: 'grp-page-item', name: 'Page Item', group_type: 'select', sources: [] }]

      const res = await policy.loadAllTopologyGroups()
      expect(policy.topologyStatus.value).toBe('error')
      expect(policy.topologyError.value).toContain('Page 2 database timeout')
      // CRITICAL: Must not fall back to groups.value!
      expect(policy.allTopologyGroups.value).toEqual([])
      expect(res).toEqual([])
    })

    it('preserves previously loaded full topology for display but marks isTopologyStale and recovers upon retry', async () => {
      const mockGroups = Array.from({ length: 120 }, (_, i) => ({
        id: `grp-${i + 1}`,
        name: `Group ${i + 1}`,
        group_type: 'select' as const,
        edges: [],
      }))

      let failSecondCall = false
      vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
        if (path === '/api/v1/policies/groups') {
          const page = Number(options?.params?.page || 1)
          if (failSecondCall && page === 2) {
            throw new ApiError(500, 'server_error', 'Transient network glitch')
          }
          if (page === 1) {
            return { items: mockGroups.slice(0, 100), page: 1, page_size: 100, total: 120 }
          }
          if (page === 2) {
            return { items: mockGroups.slice(100), page: 2, page_size: 100, total: 120 }
          }
        }
        return { items: [], total: 0 }
      })

      const policy = usePolicy()

      // First run succeeds completely
      await policy.loadAllTopologyGroups()
      expect(policy.topologyStatus.value).toBe('ready')
      expect(policy.allTopologyGroups.value).toHaveLength(120)
      expect(policy.isTopologyStale.value).toBe(false)

      // Second run fails on page 2
      failSecondCall = true
      await policy.loadAllTopologyGroups(true)
      expect(policy.topologyStatus.value).toBe('error')
      expect(policy.isTopologyStale.value).toBe(true)
      // Preserved for display!
      expect(policy.allTopologyGroups.value).toHaveLength(120)

      // Retry succeeds
      failSecondCall = false
      await policy.loadAllTopologyGroups(true)
      expect(policy.topologyStatus.value).toBe('ready')
      expect(policy.isTopologyStale.value).toBe(false)
      expect(policy.allTopologyGroups.value).toHaveLength(120)
    })

    it('retains the last complete topology when the total changes between pages', async () => {
      const get = vi.spyOn(api, 'get').mockResolvedValueOnce({
        items: [{ id: 'saved', name: 'Saved topology', group_type: 'select' }], total: 1,
      })
      const policy = usePolicy()
      await policy.loadAllTopologyGroups()
      expect(policy.allTopologyGroups.value.map(group => group.id)).toEqual(['saved'])

      get.mockImplementation(async (_path, options) => options?.params?.page === 1
        ? { items: [{ id: 'new-one', name: 'New one', group_type: 'select' }], total: 2 }
        : { items: [{ id: 'new-two', name: 'New two', group_type: 'select' }], total: 3 })
      await policy.loadAllTopologyGroups(true)

      expect(policy.topologyStatus.value).toBe('error')
      expect(policy.isTopologyStale.value).toBe(true)
      expect(policy.allTopologyGroups.value.map(group => group.id)).toEqual(['saved'])
    })

    it('decouples list search and pagination from allTopologyGroups', async () => {
      const mockAllGroups = Array.from({ length: 80 }, (_, i) => ({
        id: `grp-${i + 1}`,
        name: `Group ${i + 1}`,
        group_type: 'select' as const,
        edges: [],
      }))

      vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
        if (path === '/api/v1/policies/groups') {
          const search = options?.params?.search
          if (search) {
            return {
              items: [{ id: 'grp-1', name: 'Group 1', group_type: 'select', edges: [] }],
              page: 1,
              page_size: 50,
              total: 1,
            }
          }
          return { items: mockAllGroups, page: 1, page_size: 100, total: 80 }
        }
        return { items: [], total: 0 }
      })

      const policy = usePolicy()
      await policy.loadAllTopologyGroups()
      expect(policy.allTopologyGroups.value).toHaveLength(80)

      // User performs search on list view
      await policy.loadGroups(1, 50, 'Group 1')
      expect(policy.groups.value).toHaveLength(1)
      expect(policy.groups.value[0].name).toBe('Group 1')

      // allTopologyGroups semantics remain full (80 groups)
      expect(policy.allTopologyGroups.value).toHaveLength(80)
      expect(policy.topologyStatus.value).toBe('ready')
    })

    it('stops paging after scope disposal even when a late response ignores cancellation', async () => {
      let finish!: (value: unknown) => void
      const get = vi.spyOn(api, 'get').mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      const scope = effectScope()
      const policy = scope.run(usePolicy)!
      const pending = policy.loadAllTopologyGroups()
      scope.stop()
      expect(get.mock.calls[0][1]?.signal?.aborted).toBe(true)
      finish({ items: [{ id: 'old' }], total: 2 })
      await pending
      expect(get).toHaveBeenCalledOnce()
      expect(policy.allTopologyGroups.value).toEqual([])
    })

    it('concurrency: slow outdated topology request does not overwrite newer successful result', async () => {
      let resolveOld!: (val: any) => void
      const oldPromise = new Promise((resolve) => {
        resolveOld = resolve
      })

      const newGroups = [
        { id: 'grp-new-1', name: 'Fresh Group 1', group_type: 'select' as const, edges: [] },
      ]
      const oldGroups = [
        { id: 'grp-old-1', name: 'Stale Group 1', group_type: 'select' as const, edges: [] },
      ]

      let callCount = 0
      vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
        if (path === '/api/v1/policies/groups') {
          callCount++
          if (callCount === 1) {
            return await oldPromise
          }
          return { items: newGroups, page: 1, page_size: 100, total: 1 }
        }
        return { items: [], total: 0 }
      })

      const policy = usePolicy()

      // Start slow request 1
      const p1 = policy.loadAllTopologyGroups(true)

      // Start fast request 2
      const p2 = policy.loadAllTopologyGroups(true)
      expect(vi.mocked(api.get).mock.calls[0][1]?.signal?.aborted).toBe(true)
      await p2

      expect(policy.topologyStatus.value).toBe('ready')
      expect(policy.allTopologyGroups.value).toHaveLength(1)
      expect(policy.allTopologyGroups.value[0].name).toBe('Fresh Group 1')

      // Resolve old request 1
      resolveOld({ items: oldGroups, page: 1, page_size: 100, total: 1 })
      await p1

      // Fresh group 1 is still the published topology!
      expect(policy.topologyStatus.value).toBe('ready')
      expect(policy.allTopologyGroups.value).toHaveLength(1)
      expect(policy.allTopologyGroups.value[0].name).toBe('Fresh Group 1')
    })

    it('empty full topology: handles total=0 cleanly, caches ready state and forces refresh on reload()', async () => {
      let fetchCount = 0
      vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
        if (path === '/api/v1/policies/groups') {
          fetchCount++
          return { items: [], page: 1, page_size: 100, total: 0 }
        }
        return { items: [], total: 0 }
      })

      const policy = usePolicy()
      expect(policy.topologyStatus.value).toBe('idle')

      // First load: 0 groups returned
      const result = await policy.loadAllTopologyGroups()
      expect(result).toEqual([])
      expect(policy.allTopologyGroups.value).toEqual([])
      expect(policy.topologyStatus.value).toBe('ready')
      expect(policy.isTopologyStale.value).toBe(false)
      expect(fetchCount).toBe(1)

      // Second load without force: returns cached [] without network request
      const cachedResult = await policy.loadAllTopologyGroups(false)
      expect(cachedResult).toEqual([])
      expect(fetchCount).toBe(1)

      // Force load (e.g. reload()): re-queries network
      await policy.loadAllTopologyGroups(true)
      expect(fetchCount).toBe(2)
    })
  })
})
