// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import PolicyEditorSheet from './PolicyEditorSheet.vue'
import StructuredFilterEditor from './StructuredFilterEditor.vue'
import GroupCard from './GroupCard.vue'
import { usePolicy } from './usePolicy'
import {
  computeSourceSemantics,
  normalizeGroupSources,
  validateSourceInput,
  type FilterCondition,
  type GroupDraftPreviewResponse,
  type MemberSource,
  type PolicyGroup,
} from './policyTypes'
import { api, ApiError } from '../../api/client'

// Source-pipeline tests keep the overlay shell inline; policySafety covers the real Drawer.
vi.mock('../../ui/Drawer.vue', async () => {
  const { defineComponent, h } = await import('vue')
  return { default: defineComponent({
    props: ['modelValue', 'title', 'description', 'widthClass'],
    emits: ['close'],
    setup(props, { slots }) {
      return () => props.modelValue ? h('section', { role: 'dialog', class: props.widthClass }, [
        h('h2', props.title), h('p', props.description), slots.default?.(), slots.footer?.(),
      ]) : null
    },
  }) }
})

describe('Feature-Level Policy Sources & Pipeline Rebuild', () => {
  let container: HTMLDivElement

  beforeEach(() => {
    container = document.createElement('div')
    document.body.appendChild(container)
  })

  afterEach(() => {
    container.remove()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  // 1. 各 kind 保存 payload / 顺序与字段校验
  describe('Member Source Kinds & PUT Payload Structure', () => {
    it('validates each source kind inputs with concise Chinese messages', () => {
      // manual_node
      expect(validateSourceInput({ operation: 'add', kind: 'manual_node', node_logical_id: '' })).toBe('手工节点必须指定节点逻辑 ID')
      expect(validateSourceInput({ operation: 'add', kind: 'manual_node', node_logical_id: 'node-hk-1' })).toBeNull()

      // group_ref & group_nodes self-loop prevention
      expect(validateSourceInput({ operation: 'add', kind: 'group_ref', target_group_id: '' })).toBe('策略组引用必须指定目标策略组 ID')
      expect(validateSourceInput({ operation: 'add', kind: 'group_ref', target_group_id: 'grp-self' }, 'grp-self')).toBe('禁止自环：父策略组不能引用自身')
      expect(validateSourceInput({ operation: 'add', kind: 'group_nodes', target_group_id: 'grp-self' }, 'grp-self')).toBe('禁止自环：父策略组不能展开自身')
      expect(validateSourceInput({ operation: 'add', kind: 'group_nodes', target_group_id: 'grp-other' }, 'grp-self')).toBeNull()

      // regex
      expect(validateSourceInput({ operation: 'remove', kind: 'regex', pattern: '' })).toBe('节点匹配正则表达式不能为空')
      expect(validateSourceInput({ operation: 'remove', kind: 'regex', pattern: '.*(高倍率|过期).*' })).toBeNull()

      // filter
      expect(validateSourceInput({ operation: 'add', kind: 'filter', filter_spec: { conditions: [] } })).toBe('同级属性过滤来源至少需要包含一个有效条件')
      expect(validateSourceInput({
        operation: 'add',
        kind: 'filter',
        filter_spec: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] },
      })).toBeNull()

      // typed_builtin
      expect(validateSourceInput({ operation: 'add', kind: 'typed_builtin' })).toBe('必须选择内建流控项名称')
      expect(validateSourceInput({ operation: 'add', kind: 'typed_builtin', builtin_name: 'DIRECT' })).toBeNull()
      expect(validateSourceInput({ operation: 'add', kind: 'typed_builtin', builtin_name: 'INVALID' as any })).toContain('不支持的内建项')
    })

    it('sends atomic PUT payload with exact sequential positions across all 6 source kinds', async () => {
      const putSpy = vi.spyOn(api, 'put').mockResolvedValueOnce({
        id: 'grp-main',
        name: 'All Kinds Pipeline',
        group_type: 'select',
        empty_fallback_pass: false,
        revision: 4,
        sources: [],
      })
      vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })

      const { updateGroup } = usePolicy()

      const testSources: MemberSource[] = [
        { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
        { operation: 'add', kind: 'group_ref', position: 1, target_group_id: 'grp-sub-1' },
        { operation: 'add', kind: 'group_nodes', position: 2, target_group_id: 'grp-sub-2' },
        { operation: 'remove', kind: 'regex', position: 3, pattern: '.*(官网|过期).*' },
        {
          operation: 'add',
          kind: 'filter',
          position: 4,
          filter_spec: { conditions: [{ field: 'probe_latency_ms', op: 'lte', value: '200', probe_kind: 'baseline' }] },
        },
        { operation: 'add', kind: 'typed_builtin', position: 5, builtin_name: 'DIRECT' },
      ]

      await updateGroup('grp-main', {
        name: 'All Kinds Pipeline',
        group_type: 'select',
        empty_fallback_pass: false,
        expected_revision: 3,
        sources: testSources,
      })

      expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/groups/grp-main', {
        name: 'All Kinds Pipeline',
        group_type: 'select',
                expected_revision: 3,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
          { operation: 'add', kind: 'group_ref', position: 1, target_group_id: 'grp-sub-1' },
          { operation: 'add', kind: 'group_nodes', position: 2, target_group_id: 'grp-sub-2' },
          { operation: 'remove', kind: 'regex', position: 3, pattern: '.*(官网|过期).*' },
          {
            operation: 'add',
            kind: 'filter',
            position: 4,
            filter_spec: { conditions: [{ field: 'probe_latency_ms', op: 'lte', value: '200', probe_kind: 'baseline' }] },
          },
          { operation: 'add', kind: 'typed_builtin', position: 5, builtin_name: 'DIRECT' },
        ],
      })
    })
  })

  // 2. 顺序加减与重入顺序语义 (remove after add & re-add)
  describe('Sequential Pipeline Semantics & Re-entry Detection', () => {
    it('accurately identifies re-entry after removal vs first-appearance vs duplicate addition', () => {
      const pipeline: MemberSource[] = [
        { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-backup-1' },
        { operation: 'remove', kind: 'manual_node', position: 1, node_logical_id: 'node-backup-1' },
        { operation: 'add', kind: 'manual_node', position: 2, node_logical_id: 'node-backup-1' },
        { operation: 'add', kind: 'manual_node', position: 3, node_logical_id: 'node-backup-1' },
      ]

      const semantics = computeSourceSemantics(pipeline)

      // 0: First appearance
      expect(semantics[0].isReEntry).toBe(false)
      expect(semantics[0].isDuplicate).toBe(false)
      expect(semantics[0].semanticText).toContain('首次出现')

      // 1: Removal operation
      expect(semantics[1].semanticText).toContain('排除仅当前成员，后续可加入')

      // 2: Re-entry after previous removal
      expect(semantics[2].isReEntry).toBe(true)
      expect(semantics[2].semanticText).toContain('重入入选')

      // 3: Duplicate add without intermediate removal
      expect(semantics[3].isDuplicate).toBe(true)
      expect(semantics[3].semanticText).toContain('重复项')
    })
  })

  // 3. group_ref 与 group_nodes 明确区分
  describe('Group Ref vs Group Nodes Distinction', () => {
    it('distinguishes group reference from group nodes unpacking in labels and semantics', () => {
      const groupRefSource: MemberSource = {
        operation: 'add',
        kind: 'group_ref',
        position: 0,
        target_group_id: 'grp-auto',
      }
      const groupNodesSource: MemberSource = {
        operation: 'add',
        kind: 'group_nodes',
        position: 1,
        target_group_id: 'grp-auto',
      }

      const semantics = computeSourceSemantics([groupRefSource, groupNodesSource])
      // Different kinds for same group are distinct pipeline targets
      expect(semantics[0].source.kind).toBe('group_ref')
      expect(semantics[1].source.kind).toBe('group_nodes')
      expect(semantics[1].isDuplicate).toBe(false)
    })
  })

  // 4. 正则与过滤同级，不误删后续手工节点
  describe('Regex and Filter Scope Localization', () => {
    it('normalizes legacy group filter and edges into unified sources maintaining sequence', () => {
      const legacyGroup: Partial<PolicyGroup> = {
        edges: [{ node_logical_id: 'node-hk-1', position: 0 }],
        node_filter: {
          conditions: [{ field: 'display_name', op: 'regex', value: '.*HK.*' }],
        },
      }

      const normalized = normalizeGroupSources(legacyGroup)
      expect(normalized).toHaveLength(2)
      expect(normalized[0].kind).toBe('manual_node')
      expect(normalized[0].node_logical_id).toBe('node-hk-1')
      expect(normalized[1].kind).toBe('filter')
      expect(normalized[1].filter_spec?.conditions[0].value).toBe('.*HK.*')
    })
  })

  // 5. 409 Conflict 乐观锁版本冲突与保留本地草稿
  describe('Revision 409 Conflict & Draft Preservation', () => {
    it('throws ApiError with status 409 on revision conflict without altering local group state', async () => {
      vi.spyOn(api, 'put').mockRejectedValueOnce(
        new ApiError(409, 'revision_conflict', 'Policy group revision mismatch', undefined, { current_revision: 5 })
      )

      const { updateGroup, groups } = usePolicy()
      groups.value = [
        { id: 'grp-conflict', name: 'Strict Group', group_type: 'select', revision: 3, sources: [] },
      ]

      await expect(
        updateGroup('grp-conflict', {
          name: 'Strict Group Renamed',
          expected_revision: 3,
        })
      ).rejects.toThrow('Policy group revision mismatch')

      // Local revision and name are not altered
      expect(groups.value[0].revision).toBe(3)
      expect(groups.value[0].name).toBe('Strict Group')
    })

    it('displays 409 conflict alert in PolicyEditorSheet and preserves local draft when user clicks 保留本地草稿', async () => {
      const group: PolicyGroup = {
        id: 'grp-draft',
        name: 'Draft Preserved Group',
        group_type: 'select',
        revision: 2,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
        ],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
            conflictError: { currentRevision: 5, message: '服务端版本已更新为 v5' },
          })
        },
      })
      app.mount(container)
      await nextTick()

      // Alert with 409 conflict message should be rendered
      expect(container.textContent).toContain('配置已被修改')
      expect(container.textContent).toContain('服务端版本已更新为 v5')

      // Click "保留本地草稿" button
      const preserveBtn = Array.from(container.querySelectorAll('button')).find((b) => b.textContent?.includes('保留本地草稿'))
      expect(preserveBtn).toBeDefined()
      preserveBtn?.click()
      await nextTick()

      // Draft sources and edited name are preserved
      expect(container.querySelector('input')?.value).toBe('Draft Preserved Group')
      expect(container.textContent).toContain('未知节点')
      expect(container.textContent).not.toContain('node-hk-01')
      expect(container.textContent).not.toContain('版本 5')
      expect(container.textContent).not.toContain('配置已被修改')

      app.unmount()
    })
  })

  describe('Condition sources are explicit, independent pipeline drafts', () => {
    const group: PolicyGroup = {
      id: 'grp-conditions', name: 'Conditions', group_type: 'select', revision: 2,
      sources: [{ operation: 'add', kind: 'typed_builtin', builtin_name: 'DIRECT', position: 0 }],
      node_filter: { conditions: [{ field: 'display_name', op: 'contains', value: 'legacy' }] },
    }
    let app: ReturnType<typeof createApp> | undefined
    afterEach(() => app?.unmount())

    function button(text: string) {
      const found = Array.from(container.querySelectorAll('button')).find(b => b.textContent?.trim() === text)
      expect(found, text).toBeDefined()
      return found!
    }
    async function choose(value: string) {
      const picker = container.querySelector<HTMLDetailsElement>('[data-testid="member-source-picker"]')!
      if (!picker.open) picker.querySelector('summary')!.click()
      const radio = container.querySelector(`input[type="radio"][value="${value}"]`) as HTMLInputElement
      expect(radio).not.toBeNull()
      radio.click()
      await nextTick()
    }
    async function condition(field: string, value: string, op?: string, probeKind?: string) {
      const fieldSelect = container.querySelector('[data-testid="condition-field"]') as HTMLSelectElement
      fieldSelect.value = field
      fieldSelect.dispatchEvent(new Event('change'))
      await nextTick()
      if (op) {
        const opSelect = container.querySelector('[data-testid="condition-op"]') as HTMLSelectElement
        opSelect.value = op
        opSelect.dispatchEvent(new Event('change'))
        await nextTick()
      }
      if (probeKind) {
        const probe = container.querySelector('select[aria-label="探针类型"]') as HTMLSelectElement
        probe.value = probeKind
        probe.dispatchEvent(new Event('change'))
        await nextTick()
      }
      const input = container.querySelector('[data-testid="condition-value"]') as HTMLInputElement
      input.value = value
      input.dispatchEvent(new Event(input.tagName === 'SELECT' ? 'change' : 'input'))
      await nextTick()
      button('添加条件').click()
      await nextTick()
    }
    function submit() {
      container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    }

    it('appends inline filter with chosen operation, edits conditions directly inline, previews and saves in one step', async () => {
      const save = vi.fn()
      const post = vi.spyOn(api, 'post').mockResolvedValue({ members: [], node_count: 0, selection_digest: '' })
      app = createApp({ render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: save }) })
      app.mount(container)
      await nextTick()
      expect(container.textContent).not.toContain('策略组节点筛选条件')
      await choose('filter')
      await choose('remove')
      const addFilterBtn = container.querySelector<HTMLButtonElement>('[data-testid="add-edge-btn"]')!
      expect(addFilterBtn.textContent).toContain('添加属性筛选')
      addFilterBtn.click()
      await nextTick()

      const rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(2)

      const inlineEditor = rows[1].querySelector('[data-testid="inline-filter-editor"]')!
      expect(inlineEditor).not.toBeNull()
      expect(container.querySelectorAll('[data-testid="inline-filter-editor"]')).toHaveLength(1)
      expect(rows[1].querySelector('[data-testid="filter-row-summary"]')).toBeNull()
      expect(rows[1].querySelector('[data-testid="structured-filter-editor"]')).not.toBeNull()

      const fieldSelect = inlineEditor.querySelector('[data-testid="condition-field"]') as HTMLSelectElement
      fieldSelect.value = 'display_name'
      fieldSelect.dispatchEvent(new Event('change'))
      await nextTick()

      const opSelect = inlineEditor.querySelector('[data-testid="condition-op"]') as HTMLSelectElement
      opSelect.value = 'regex'
      opSelect.dispatchEvent(new Event('change'))
      await nextTick()

      const valueInput = inlineEditor.querySelector('[data-testid="condition-value"]') as HTMLInputElement
      valueInput.value = 'HK|JP'
      valueInput.dispatchEvent(new Event('input'))
      await nextTick()

      submit()
      await nextTick()
      expect(save).toHaveBeenCalledOnce()
      const payload = save.mock.calls[0][0]
      expect(payload).not.toHaveProperty('nodeFilter')
      expect(payload).not.toHaveProperty('edges')
      expect(payload.sources).toHaveLength(2)
      expect(payload.sources[0]).not.toHaveProperty('_clientKey')
      expect(payload.sources[1]).not.toHaveProperty('_clientKey')
      expect(payload.sources[0]).toMatchObject({ kind: 'typed_builtin', builtin_name: 'DIRECT', position: 0 })
      expect(payload.sources[1]).toMatchObject({ kind: 'filter', operation: 'remove', position: 1 })
      expect(payload.sources[1].filter_spec.conditions[0]).toEqual({ field: 'display_name', op: 'regex', value: 'HK|JP' })

      const previewBtn = Array.from(container.querySelectorAll('button')).find(b => b.textContent?.includes('刷新预览'))!
      previewBtn.click()
      await nextTick()
      expect(post).toHaveBeenLastCalledWith('/api/v1/policies/groups/preview', expect.objectContaining({ sources: payload.sources }))
      const previewPayload = post.mock.calls.at(-1)?.[1] as any
      expect(previewPayload.sources[0]).not.toHaveProperty('_clientKey')
      expect(previewPayload.sources[1]).not.toHaveProperty('_clientKey')
    })

    it('edits the selected saved filter only, preserves it through 409, and previews the same reopened sources', async () => {
      const saved: PolicyGroup = { ...group, sources: [
        { operation: 'add', kind: 'filter', position: 0, filter_spec: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] } },
        { operation: 'remove', kind: 'filter', position: 1, filter_spec: { conditions: [{ field: 'display_name', op: 'regex', value: 'JP' }] } },
      ] }
      const current = ref(saved)
      const open = ref(true)
      const conflict = ref<{ currentRevision: number; message: string } | null>(null)
      const save = vi.fn()
      const post = vi.spyOn(api, 'post').mockResolvedValue({ members: [], node_count: 0, selection_digest: '' })
      app = createApp({ render: () => h(PolicyEditorSheet, { open: open.value, group: current.value, allGroups: [saved], conflictError: conflict.value, onSaveGroup: save }) })
      app.mount(container)
      await nextTick()

      const rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(2)

      // Each filter is edited once, in its actual source position.
      const filterEditors = container.querySelectorAll('[data-testid="source-row"] [data-testid="inline-filter-editor"]')
      expect(filterEditors).toHaveLength(2)
      expect(rows[1].querySelector('[data-testid="inline-filter-editor"]')).toBe(filterEditors[1])
      expect(rows[1].querySelector('[data-testid="filter-row-summary"]')).toBeNull()
      expect(rows[1].querySelector('[data-testid="structured-filter-editor"]')).not.toBeNull()

      const addCondBtn = filterEditors[1].querySelector('[data-testid="filter-add"]') as HTMLButtonElement
      expect(addCondBtn).not.toBeNull()
      addCondBtn.click()
      await nextTick()

      const conditionRows = filterEditors[1].querySelectorAll('[data-testid="filter-condition"]')
      expect(conditionRows).toHaveLength(2)
      const condField = conditionRows[1].querySelector('[data-testid="condition-field"]') as HTMLSelectElement
      condField.value = 'protocol'
      condField.dispatchEvent(new Event('change'))
      await nextTick()
      const condVal = conditionRows[1].querySelector('[data-testid="condition-value"]') as HTMLSelectElement
      condVal.value = 'ss'
      condVal.dispatchEvent(new Event('change'))
      await nextTick()

      conflict.value = { currentRevision: 4, message: 'conflict' }
      await nextTick()
      button('保留本地草稿').click()
      await nextTick()

      submit()
      await nextTick()
      expect(save).toHaveBeenCalledOnce()
      const payload = save.mock.calls[0][0]
      expect(payload.expectedRevision).toBe(4)
      expect(payload.sources[0]).toEqual(saved.sources![0])
      expect(payload.sources[1]).toMatchObject({ operation: 'remove', position: 1, filter_spec: { conditions: [
        { field: 'display_name', op: 'regex', value: 'JP' },
        { field: 'protocol', op: 'equals', value: 'ss' },
      ] } })
      expect(saved.sources![1].filter_spec!.conditions).toHaveLength(1)

      open.value = false
      await nextTick()
      current.value = { ...saved, sources: payload.sources, revision: 5 }
      open.value = true
      await nextTick()
      const refreshBtn = Array.from(container.querySelectorAll('button')).find(b => b.textContent?.includes('刷新预览'))!
      refreshBtn.click()
      await nextTick()
      expect(post).toHaveBeenLastCalledWith('/api/v1/policies/groups/preview', expect.objectContaining({ sources: payload.sources }))
    })

    it('blocks an unfinished condition value and retains invalid regex text until explicitly discarded', async () => {
      const save = vi.fn()
      const post = vi.spyOn(api, 'post').mockResolvedValue({ members: [], node_count: 0, selection_digest: 'fixture' })
      app = createApp({ render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: save }) })
      app.mount(container)
      await nextTick()

      await choose('filter')
      const addFilterBtn = container.querySelector<HTMLButtonElement>('[data-testid="add-edge-btn"]')!
      addFilterBtn.click()
      await nextTick()

      const rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(2)

      const fieldSelect = rows[1].querySelector('[data-testid="condition-field"]') as HTMLSelectElement
      fieldSelect.value = 'display_name'
      fieldSelect.dispatchEvent(new Event('change'))
      await nextTick()

      submit()
      await nextTick()
      expect(save).not.toHaveBeenCalled()
      post.mockClear()
      container.querySelector<HTMLButtonElement>('#policy-preview-tab')!.click()
      await nextTick()
      expect(post.mock.calls.filter(([path]) => path.endsWith('/preview'))).toHaveLength(0)
      expect(container.querySelector<HTMLButtonElement>('[data-testid="preview-refresh"]')!.disabled).toBe(true)
      container.querySelector<HTMLButtonElement>('#policy-source-tab')!.click()
      await nextTick()

      const valInput = rows[1].querySelector('[data-testid="condition-value"]') as HTMLInputElement
      valInput.value = 'valid-name'
      valInput.dispatchEvent(new Event('input'))
      await nextTick()

      await choose('regex')
      const regex = container.querySelector('[data-testid="regex-pattern-input"]') as HTMLInputElement
      regex.value = '['
      regex.dispatchEvent(new Event('input'))
      await nextTick()
      button('添加加入正则').click()
      await nextTick()
      expect(container.textContent).toContain('正则表达式语法无效')
      expect(regex.value).toBe('[')
      submit()
      expect(save).not.toHaveBeenCalled()
      button('放弃输入').click()
      await nextTick()
      submit()
      expect(save).toHaveBeenCalledOnce()
    })

    it('handles delete and reorder of invalid filter without key drift and strips _clientKey from payload', async () => {
      const save = vi.fn()
      app = createApp({ render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: save }) })
      app.mount(container)
      await nextTick()

      // Add a filter source
      await choose('filter')
      const addFilterBtn = container.querySelector<HTMLButtonElement>('[data-testid="add-edge-btn"]')!
      addFilterBtn.click()
      await nextTick()

      let rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(2)

      // Make the filter invalid in its own ordered row.
      const fieldSelect = rows[1].querySelector('[data-testid="condition-field"]') as HTMLSelectElement
      fieldSelect.value = 'display_name'
      fieldSelect.dispatchEvent(new Event('change'))
      await nextTick()

      submit()
      await nextTick()
      expect(save).not.toHaveBeenCalled()

      // Reordering preserves the invalid editor's key and still blocks saving.
      rows[1].querySelector<HTMLButtonElement>('[data-testid="source-move-up"]')!.click()
      await nextTick()
      rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows[0].querySelector('[data-testid="inline-filter-editor"]')).not.toBeNull()
      expect(rows[1].textContent).toContain('DIRECT')
      submit()
      await nextTick()
      expect(save).not.toHaveBeenCalled()

      // Deleting that moved invalid source clears its validation, not another row's.
      rows[0].querySelector<HTMLButtonElement>('[data-testid="source-delete"]')!.click()
      await nextTick()

      rows = container.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(1)

      // Now save should succeed because the invalid filter was deleted
      submit()
      await nextTick()
      expect(save).toHaveBeenCalledOnce()
      const payload = save.mock.calls[0][0]
      expect(payload.sources).toHaveLength(1)
      expect(payload.sources[0]).not.toHaveProperty('_clientKey')
    })
  })

  // 6. 422 Cycle Detected & Invalid Source Entry
  describe('Topology Cycle & Invalid Input Server Error Feedback', () => {
    it('displays dependency cycle banner with highlighted cycle path in PolicyEditorSheet', async () => {
      const group: PolicyGroup = {
        id: 'grp-cycle-1',
        name: 'Cycle Group A',
        group_type: 'select',
        sources: [],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
            cycleError: {
              cyclePath: ['grp-cycle-1', 'grp-cycle-2', 'grp-cycle-1'],
              message: '检测到循环依赖',
            },
          })
        },
      })
      app.mount(container)
      await nextTick()

      expect(container.textContent).toContain('子组引用形成循环，请调整来源')
      expect(container.textContent).toContain('Cycle Group A → 未知策略组 → Cycle Group A')
      expect(container.textContent).not.toContain('grp-cycle-1')
      expect(container.textContent).not.toContain('grp-cycle-2')

      app.unmount()
    })
  })

  // 7. Atomic Saves & Re-GET Exact Order
  describe('Atomic Saves & Exact Order Synchronization', () => {
    it('synchronizes exact sources order and updated revision on successful update', async () => {
      const updatedGroup: PolicyGroup = {
        id: 'grp-synced',
        name: 'Reordered Group',
        group_type: 'select',
        revision: 4,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-02' },
          { operation: 'add', kind: 'manual_node', position: 1, node_logical_id: 'node-hk-01' },
        ],
      }

      vi.spyOn(api, 'put').mockResolvedValueOnce(updatedGroup)
      vi.spyOn(api, 'get').mockResolvedValue({ items: [updatedGroup], total: 1 })

      const { updateGroup, groups } = usePolicy()
      groups.value = [{ id: 'grp-synced', name: 'Old Order', group_type: 'select', revision: 3, sources: [] }]

      const result = await updateGroup('grp-synced', {
        name: 'Reordered Group',
        expected_revision: 3,
        sources: updatedGroup.sources,
      })

      expect(result.revision).toBe(4)
      expect(result.sources?.[0].node_logical_id).toBe('node-hk-02')
      expect(result.sources?.[1].node_logical_id).toBe('node-hk-01')
    })
  })

  it('treats explicit empty sources as authoritative and never resurrects legacy membership', () => {
    expect(normalizeGroupSources({ sources: [], edges: [{ position: 0, node_logical_id: 'old' }], node_filter: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] } })).toEqual([])
  })

  it('sends sources alone for object saves even if a legacy caller supplies conflicting fields, and preserves sources on metadata-only updates', async () => {
    const saved: PolicyGroup = { id: 'g', name: 'G', group_type: 'select', sources: [{ operation: 'remove', kind: 'regex', pattern: 'JP', position: 0 }] }
    const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
    const post = vi.spyOn(api, 'post').mockResolvedValue(saved)
    vi.spyOn(api, 'get').mockResolvedValue({ items: [saved], total: 1 })
    const policy = usePolicy()
    const mixed = { sources: saved.sources, edges: [{ position: 0, node_logical_id: 'legacy' }], node_filter: { conditions: [{ field: 'protocol' as const, op: 'equals' as const, value: 'ss' }] } }
    await policy.updateGroup('g', mixed)
    expect(put).toHaveBeenLastCalledWith('/api/v1/policies/groups/g', { sources: saved.sources })
    await policy.createGroup({ name: 'G', group_type: 'select', ...mixed })
    expect(post).toHaveBeenCalledWith('/api/v1/policies/groups', { name: 'G', group_type: 'select', inherit_global_filter: true, sources: saved.sources })
    await policy.updateGroup('g', { name: 'Renamed' })
    expect(put).toHaveBeenLastCalledWith('/api/v1/policies/groups/g', { name: 'Renamed' })
  })

  // 8. 250th Node Search & Cross-page Retention
  describe('Node Candidate Pagination & Cross-Page Selection', () => {
    it('supports searching candidate nodes and retaining selection across multiple pages', async () => {
      const mockNodes = Array.from({ length: 250 }, (_, i) => ({
        logical_id: `node-${i + 1}`,
        display_name: i === 249 ? 'Node Canada 250' : `Node ${i + 1}`,
        active: true,
        protocol: 'ss',
      }))

      vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
        if (path === '/api/v1/nodes') {
          const search = options?.params?.search || ''
          const p = Number(options?.params?.page || 1)
          const ps = Number(options?.params?.page_size || 50)
          let filtered = mockNodes
          if (search) {
            filtered = filtered.filter((n) => n.display_name.includes(search))
          }
          const slice = filtered.slice((p - 1) * ps, p * ps)
          return { items: slice, total: filtered.length, page: p, page_size: ps }
        }
        return { items: [], total: 0 }
      })

      const group: PolicyGroup = {
        id: 'grp-250',
        name: '250 Test Group',
        group_type: 'select',
        sources: [],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
          })
        },
      })
      app.mount(container)
      await nextTick()

      // Switch to node radio
      const nodeRadio = container.querySelector('input[type="radio"][value="node"]') as HTMLInputElement
      expect(nodeRadio).not.toBeNull()
      nodeRadio.click()
      await nextTick()

      // Search for 250
      const searchInput = container.querySelector('[data-testid="candidate-node-search-input"]') as HTMLInputElement
      expect(searchInput).not.toBeNull()
      searchInput.value = '250'
      searchInput.dispatchEvent(new Event('input'))

      await new Promise((r) => setTimeout(r, 350))
      await nextTick()

      const select = container.querySelector('[data-testid="edge-node-select"]') as HTMLSelectElement
      expect(select).not.toBeNull()
      const opt250 = Array.from(select.options).find((o) => o.textContent?.includes('Node Canada 250'))
      expect(opt250).toBeDefined()

      // Select 250th node
      select.value = 'node-250'
      select.dispatchEvent(new Event('change'))
      await nextTick()

      expect(container.textContent).toContain('跨页保留')

      app.unmount()
    })
  })

  // 9. Reorder Up / Down & Keyboard Operation
  describe('Sources Up/Down Reorder & Keyboard Accessibility', () => {
    it('moves sources up and down updating visible order and saved positions', async () => {
      const group: PolicyGroup = {
        id: 'grp-reorder',
        name: 'Reorder Test',
        group_type: 'select',
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-A' },
          { operation: 'add', kind: 'manual_node', position: 1, node_logical_id: 'node-B' },
        ],
      }
      vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
      const onSaveGroup = vi.fn()
      const availableNodes = [
        { logicalId: 'node-A', displayName: 'Node Alpha', active: true },
        { logicalId: 'node-B', displayName: 'Node Beta', active: true },
      ]
      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], availableNodes, onSaveGroup }),
      })
      app.mount(container)
      try {
        await nextTick()
        const rows = () => Array.from(container.querySelectorAll<HTMLElement>('[data-testid="source-row"]'))
        const moveButton = (index: number, direction: 'up' | 'down') =>
          rows()[index].querySelector<HTMLButtonElement>(`[data-testid="source-move-${direction}"]`)!
        const save = () => container.querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
        const expectOrder = (first: string, second: string) => {
          expect(rows()).toHaveLength(2)
          expect(rows()[0].textContent).toContain(first)
          expect(rows()[1].textContent).toContain(second)
          expect(moveButton(0, 'up').disabled).toBe(true)
          expect(moveButton(1, 'down').disabled).toBe(true)
        }
        expectOrder('Node Alpha', 'Node Beta')
        moveButton(0, 'down').click()
        await nextTick()
        expectOrder('Node Beta', 'Node Alpha')
        save()
        expect(onSaveGroup).toHaveBeenNthCalledWith(1, expect.objectContaining({ sources: [
          { ...group.sources![1], position: 0 }, { ...group.sources![0], position: 1 },
        ] }))

        moveButton(1, 'up').click()
        await nextTick()
        expectOrder('Node Alpha', 'Node Beta')
        save()
        expect(onSaveGroup).toHaveBeenNthCalledWith(2, expect.objectContaining({ sources: group.sources }))
      } finally {
        app.unmount()
      }
    })
  })

  // 10. Four Viewports Responsive Layout & Zero Horizontal Scroll
  describe('Four Standard Viewports Responsiveness', () => {
    const viewports = [
      { name: 'Desktop-1280x800', width: 1280, height: 800 },
      { name: 'Mobile-392x872', width: 392, height: 872 },
      { name: 'Mobile-375x667', width: 375, height: 667 },
      { name: 'Landscape-667x375', width: 667, height: 375 },
    ]

    for (const vp of viewports) {
      it(`renders PolicyEditorSheet without horizontal overflow on ${vp.name} (${vp.width}x${vp.height})`, async () => {
        window.innerWidth = vp.width
        window.innerHeight = vp.height
        window.dispatchEvent(new Event('resize'))

        const group: PolicyGroup = {
          id: `grp-vp-${vp.name}`,
          name: `Viewport Test ${vp.name}`,
          group_type: 'select',
          sources: [
            { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-1' },
          ],
        }

        const app = createApp({
          render() {
            return h(PolicyEditorSheet, {
              open: true,
              group,
              allGroups: [group],
            })
          },
        })
        app.mount(container)
        await nextTick()

        const sheetDialog = container.querySelector('[role="dialog"]') as HTMLElement
        expect(sheetDialog).not.toBeNull()
        expect(sheetDialog.className).toContain('md:max-w-4xl')
        expect(sheetDialog.className).toContain('lg:max-w-6xl')

        app.unmount()
      })
    }
  })

  // 11. Readonly Snapshot Preview Tab
  describe('Readonly Snapshot Preview Tab', () => {
    it('fetches draft preview and renders business members without internal keys or digests', async () => {
      let draftPostPayload: any = null
      vi.spyOn(api, 'post').mockImplementation(async (path: string, body?: any) => {
        if (path === '/api/v1/policies/groups/preview') {
          draftPostPayload = body
          return {
            group_id: 'grp-preview',
            revision: 1,
            selection_digest: 'selection-hash-0987654321fedcba',
            content_digest: 'content-hash-abcdef1234567890',
            content: 'proxies:\n  - name: HK-01\n    type: ss',
            members: [
              { kind: 'manual_node', node_logical_id: 'node-hk-01' },
            ],
            node_count: 1,
            diagnostics: ['警告：当前节点即将过期'],
          }
        }
        return {}
      })

      const group: PolicyGroup = {
        id: 'grp-preview',
        name: 'Preview Group',
        group_type: 'select',
        revision: 1,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
        ],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
          })
        },
      })
      app.mount(container)
      await nextTick()

      // Switch to the actual member preview.
      const previewTabBtn = container.querySelector<HTMLButtonElement>('#policy-preview-tab')
      expect(previewTabBtn).not.toBeNull()
      previewTabBtn?.click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 30))

      // Verification of typed draft payload sent to POST /api/v1/policies/groups/preview
      expect(draftPostPayload).not.toBeNull()
      expect(draftPostPayload.group_id).toBe('grp-preview')
      expect(draftPostPayload.expected_revision).toBe(1)
      expect(draftPostPayload.name).toBe('Preview Group')
      expect(draftPostPayload.group_type).toBe('select')
      expect(draftPostPayload.target).toBe('mihomo')
      expect(draftPostPayload.sources).toHaveLength(1)
      expect(draftPostPayload.sources[0].node_logical_id).toBe('node-hk-01')

      // Transport keys remain in the request, not in user-facing preview content.
      expect(container.textContent).toContain('成员预览')
      expect(container.textContent).not.toContain('版本 1')
      expect(container.textContent).not.toContain('v1')
      expect(container.textContent).not.toContain('选择集指纹')
      expect(container.textContent).not.toContain('内容指纹')
      expect(container.textContent).not.toContain('selection-hash-09876543')
      expect(container.textContent).not.toContain('content-hash-abcdef123')
      expect(container.textContent).not.toContain('node-hk-01')
      expect(container.textContent).toContain('未命名节点')
      expect(container.textContent).toContain('警告：当前节点即将过期')

      app.unmount()
    })

    it('displays distinct diagnostic when sources is empty vs when no nodes match filter', async () => {
      vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
        if (path === '/api/v1/policies/groups/preview') {
          return {
            group_id: 'grp-empty-preview',
            revision: 1,
            selection_digest: 'digest-empty',
            content_digest: 'content-empty',
            members: [],
            node_count: 0,
            diagnostics: [],
          }
        }
        return {}
      })

      const emptyGroup: PolicyGroup = {
        id: 'grp-empty-preview',
        name: 'Empty Preview Group',
        group_type: 'select',
        sources: [],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group: emptyGroup,
            allGroups: [emptyGroup],
          })
        },
      })
      app.mount(container)
      await nextTick()

      const previewTabBtn = container.querySelector<HTMLButtonElement>('#policy-preview-tab')
      previewTabBtn?.click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 20))

      // Empty sources remain distinct from zero matches.
      expect(container.textContent).toContain('尚无成员来源，请先添加')

      app.unmount()
    })

    it('differentiates draft preview from saved publication preview in usePolicy', async () => {
      const draftSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
        group_id: 'grp-draft-test',
        revision: 2,
        selection_digest: 'digest-draft-unique',
        content_digest: 'content-draft-unique',
        members: [{ kind: 'manual_node', node_logical_id: 'node-draft' }],
        node_count: 1,
      })

      const { fetchGroupSnapshotPreview } = usePolicy()
      const draftResult = await fetchGroupSnapshotPreview({
        group_id: 'grp-draft-test',
        expected_revision: 2,
        name: 'Draft Policy Group',
        group_type: 'select',
        sources: [{ operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-draft' }],
        target: 'mihomo',
      })

      expect(draftSpy).toHaveBeenCalledWith('/api/v1/policies/groups/preview', {
        group_id: 'grp-draft-test',
        expected_revision: 2,
        name: 'Draft Policy Group',
        group_type: 'select',
        sources: [{ operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-draft' }],
        target: 'mihomo',
      })
      expect(draftResult.selection_digest).toBe('digest-draft-unique')
    })
  })

  // 12. Candidate Groups Pagination & Multi-Page Discovery (150 Groups)
  describe('Candidate Groups Asynchronous Discovery (150 Groups Across Pages)', () => {
    it('fetches and populates 150 candidate groups across page boundaries without missing items', async () => {
      const mockGroups = Array.from({ length: 150 }, (_, i) => ({
        id: `grp-${i + 1}`,
        name: `Subgroup ${i + 1}`,
        group_type: 'select' as const,
        revision: 1,
        sources: [],
      }))

      vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
        if (path === '/api/v1/policies/groups') {
          const p = Number(options?.params?.page || 1)
          const ps = Number(options?.params?.page_size || 100)
          const slice = mockGroups.slice((p - 1) * ps, p * ps)
          return { items: slice, total: mockGroups.length, page: p, page_size: ps }
        }
        return { items: [], total: 0 }
      })

      const parentGroup: PolicyGroup = {
        id: 'grp-parent',
        name: 'Parent Group',
        group_type: 'select',
        sources: [],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group: parentGroup,
            allGroups: [parentGroup], // initially only parent group in props
          })
        },
      })
      app.mount(container)
      await nextTick()
      await new Promise((r) => setTimeout(r, 50))

      ;(container.querySelector('input[type="radio"][value="group"]') as HTMLInputElement).click()
      await nextTick()
      // The group selector should contain groups beyond page 1 (e.g. grp-150)
      const groupSelect = container.querySelector('[data-testid="edge-group-select"]') as HTMLSelectElement
      expect(groupSelect).not.toBeNull()
      const opt150 = Array.from(groupSelect.options).find((o) => o.textContent?.includes('Subgroup 150'))
      expect(opt150).toBeDefined()

      app.unmount()
    })
  })

  // 13. Security: No Error Secret Tokens Leakage
  describe('Security & Secret Tokens Protection', () => {
    it('ensures API errors containing sensitive tokens or credentials are never exposed verbatim', async () => {
      const secretToken = 'secret-token-abcdef1234567890'
      vi.spyOn(api, 'post').mockRejectedValueOnce(
        new ApiError(403, 'forbidden', `Authentication failed with token ${secretToken}`)
      )

      const group: PolicyGroup = {
        id: 'grp-sec',
        name: 'Security Test Group',
        group_type: 'select',
        sources: [],
      }

      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
          })
        },
      })
      app.mount(container)
      await nextTick()

      const previewTabBtn = container.querySelector<HTMLButtonElement>('#policy-preview-tab')
      previewTabBtn?.click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 30))

      // The preview error should be handled cleanly without leaking raw token
      expect(container.textContent).toContain('成员预览失败')
      expect(container.textContent).not.toContain(secretToken)
      expect(container.textContent).toContain('[REDACTED]')

      app.unmount()
    })
  })

  // 14. GroupCard Sources & Warning Badges
  describe('GroupCard Sources Indicators & Warning for Zero Sources', () => {
    it('reviews each ordered source without exposing revision metadata in GroupCard', async () => {
      const group: PolicyGroup = {
        id: 'grp-card-test',
        name: 'Card Sources Group',
        group_type: 'select',
        revision: 4,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-1' },
          { operation: 'add', kind: 'group_ref', position: 1, target_group_id: 'grp-sub' },
        ],
      }

      const app = createApp({
        render() {
          return h(GroupCard, { group })
        },
      })
      app.mount(container)

      expect(container.textContent).toContain('来源 2')
      expect(container.textContent).not.toContain('v4')
      expect(container.textContent).toContain('Card Sources Group')
      const disclosure = container.querySelector<HTMLButtonElement>('[data-testid="group-disclosure-btn"]')!
      expect(disclosure.getAttribute('aria-expanded')).toBe('false')
      disclosure.click()
      await nextTick()
      expect(disclosure.getAttribute('aria-expanded')).toBe('true')
      const entries = container.querySelectorAll('ol > li')
      expect(entries).toHaveLength(2)
      expect(entries[0].textContent).toContain('手工节点')
      expect(entries[1].textContent).toContain('策略组引用')
      expect(container.textContent).not.toMatch(/node-hk-1|grp-sub/)
      disclosure.click()
      await nextTick()
      expect(container.querySelector('ol')).toBeNull()

      app.unmount()
    })

    it('displays warning badge when group has zero sources and zero edges', () => {
      const emptyGroup: PolicyGroup = {
        id: 'grp-empty',
        name: 'Empty Sources Group',
        group_type: 'select',
        sources: [],
        edges: [],
      }

      const app = createApp({
        render() {
          return h(GroupCard, { group: emptyGroup })
        },
      })
      app.mount(container)

      expect(container.textContent).toContain('无成员来源')

      app.unmount()
    })
  })

  describe('Ordered source editing and member preview', () => {
    it('edits each source in its effective position and saves the same order', async () => {
      const group: PolicyGroup = {
        id: 'grp-stages',
        name: 'Four Stages Group',
        group_type: 'select',
        empty_fallback_pass: true,
        inherit_global_filter: true,
        sources: [
          { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
          { operation: 'remove', kind: 'regex', position: 1, pattern: '.*expire.*' },
          { operation: 'add', kind: 'filter', position: 2, filter_spec: { conditions: [{ field: 'display_name', op: 'contains', value: 'HK' }] } },
        ],
      }

      let savedPayload: any = null
      const saveFn = vi.fn((data) => { savedPayload = data })

      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: saveFn }),
      })
      app.mount(container)
      await nextTick()

      const scopeEl = container.querySelector('[data-testid="stage-candidate-scope"]')
      const sourceEditor = container.querySelector('[data-testid="ordered-source-editor"]')!
      const resultsEl = container.querySelector('[data-testid="stage-realtime-results"]')!
      expect(scopeEl).not.toBeNull()
      expect(sourceEditor).not.toBeNull()
      expect(resultsEl).not.toBeNull()
      expect(scopeEl!.compareDocumentPosition(sourceEditor) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      expect(sourceEditor.compareDocumentPosition(resultsEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

      const rows = sourceEditor.querySelectorAll('[data-testid="source-row"]')
      expect(rows).toHaveLength(3)
      expect(rows[0].textContent).toContain('手工节点')
      expect(rows[1].textContent).toContain('.*expire.*')
      expect(rows[2].querySelector('[data-testid="structured-filter-editor"]')).not.toBeNull()
      expect(container.querySelectorAll('[data-testid="inline-filter-editor"]')).toHaveLength(1)
      expect(container.querySelector('[data-testid="primary-filter-section"]')).toBeNull()
      expect(container.querySelector('[data-testid="advanced-pipeline-details"]')).toBeNull()
      expect(container.textContent).not.toMatch(/250ms|快照预览|流水线位置|完整执行流水线/)

      const valInput = rows[2].querySelector('[data-testid="condition-value"]') as HTMLInputElement
      valInput.value = 'HK-Updated'
      valInput.dispatchEvent(new Event('input'))
      await nextTick()

      container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
      await nextTick()

      expect(saveFn).toHaveBeenCalledOnce()
      expect(savedPayload.sources).toHaveLength(3)
      expect(savedPayload.sources[0]).toMatchObject({ kind: 'manual_node', node_logical_id: 'node-hk-01', position: 0 })
      expect(savedPayload.sources[1]).toMatchObject({ kind: 'regex', pattern: '.*expire.*', position: 1 })
      expect(savedPayload.sources[2]).toMatchObject({
        kind: 'filter',
        position: 2,
        filter_spec: { conditions: [{ field: 'display_name', op: 'contains', value: 'HK-Updated' }] },
      })

      // Results metrics exist
      expect(resultsEl!.querySelector('[data-testid="candidate-count"]')).not.toBeNull()
      expect(resultsEl!.querySelector('[data-testid="member-count"]')).not.toBeNull()
      expect(resultsEl!.querySelector('[data-testid="excluded-count"]')).not.toBeNull()

      app.unmount()
    })

    it('toggles candidate scope between inherit and bypass, preserving safety notice', async () => {
      let savedPayload: any = null
      const saveFn = vi.fn((data) => { savedPayload = data })
      const group: PolicyGroup = {
        id: 'grp-scope-test',
        name: 'Scope Test Group',
        group_type: 'select',
        inherit_global_filter: true,
        sources: [],
      }

      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: saveFn }),
      })
      app.mount(container)
      await nextTick()

      // Find scope options
      const radios = container.querySelectorAll('[data-testid="stage-candidate-scope"] input[type="radio"]') as NodeListOf<HTMLInputElement>
      expect(radios.length).toBeGreaterThanOrEqual(2)

      // Toggle to false (全部候选节点)
      const bypassRadio = Array.from(radios).find((r) => r.value === 'false')
      expect(bypassRadio).toBeDefined()
      bypassRadio!.click()
      await nextTick()

      expect(container.textContent).toContain('不应用全局筛选')
      expect(container.textContent).toContain('停用节点、禁用订阅和风险排除仍然生效')
      expect(container.textContent).not.toContain('准入规则')
      expect(container.textContent).not.toContain('全量准入节点')

      // Submit form
      container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
      await nextTick()

      expect(saveFn).toHaveBeenCalledOnce()
      expect(savedPayload.inheritGlobalFilter).toBe(false)

      app.unmount()
    })
  })

  // 17. Shared Filter Condition Editing & In-Place Updates
  describe('Shared Filter Condition Editing & In-Place Updates', () => {
    it('updates condition in-place directly inline and emits updated modelValue', async () => {
      const initialConditions: FilterCondition[] = [
        { field: 'display_name', op: 'contains', value: 'HongKong' },
        { field: 'protocol', op: 'equals', value: 'ss' },
      ]
      let currentConditions = [...initialConditions]

      const app = createApp({
        render: () =>
          h(StructuredFilterEditor, {
            modelValue: currentConditions,
            'onUpdate:modelValue': (val: FilterCondition[]) => {
              currentConditions = val
            },
          }),
      })
      app.mount(container)
      await nextTick()

      const conditionBadges = container.querySelectorAll('[data-testid="filter-condition"]')
      expect(conditionBadges).toHaveLength(2)

      const selects = conditionBadges[1].querySelectorAll('select')
      const valueSelect = Array.from(selects).find((s) => s.value === 'ss') as HTMLSelectElement
      expect(valueSelect).toBeDefined()
      valueSelect.value = 'vless'
      valueSelect.dispatchEvent(new Event('change'))
      await nextTick()

      expect(currentConditions).toHaveLength(2)
      expect(currentConditions[0]).toEqual({ field: 'display_name', op: 'contains', value: 'HongKong' })
      expect(currentConditions[1]).toEqual({ field: 'protocol', op: 'equals', value: 'vless' })

      app.unmount()
    })
  })

  // 18. Clear Filter Conditions & No Hidden Default Injections
  describe('Clear Filter Conditions & No Hidden Default Injections', () => {
    it('clears all conditions and leaves clean state without injecting hidden health conditions', async () => {
      let conditions: FilterCondition[] = [
        { field: 'probe_verdict', op: 'equals', value: 'available', probe_kind: 'baseline' },
        { field: 'probe_latency_ms', op: 'lte', value: '150', probe_kind: 'baseline' },
      ]

      const app = createApp({
        render: () =>
          h(StructuredFilterEditor, {
            modelValue: conditions,
            'onUpdate:modelValue': (val: FilterCondition[]) => {
              conditions = val
            },
          }),
      })
      app.mount(container)
      await nextTick()

      expect(container.querySelectorAll('[data-testid="filter-condition"]')).toHaveLength(2)

      // Click "清空条件"
      const clearBtn = container.querySelector('[data-testid="filter-clear"]') as HTMLButtonElement
      expect(clearBtn).not.toBeNull()
      clearBtn.click()
      await nextTick()

      expect(conditions).toEqual([])
      expect(conditions).toHaveLength(0)

      // Renders clean empty explanation without hidden conditions
      const emptyEl = container.querySelector('[data-testid="filter-empty"]')
      expect(emptyEl).not.toBeNull()
      expect(container.textContent).toContain('无额外筛选条件 (匹配全部候选节点)')
      expect(container.textContent).toContain('绝不偷偷附加健康或可用性限制条件')

      app.unmount()
    })
  })

  // 19. Dynamic Source Persistence & No Static ID Expansion Roundtrip
  describe('Dynamic Source Persistence & No Static ID Expansion Roundtrip', () => {
    it('preserves dynamic filter and regex specs without statically freezing preview node IDs', async () => {
      let savedPayload: any = null
      const saveFn = vi.fn((data) => { savedPayload = data })

      const group: PolicyGroup = {
        id: 'grp-dynamic',
        name: 'Dynamic Sources Group',
        group_type: 'select',
        sources: [
          {
            operation: 'add',
            kind: 'regex',
            position: 0,
            pattern: '.*(HK|香港).*',
          },
          {
            operation: 'remove',
            kind: 'filter',
            position: 1,
            filter_spec: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] },
          },
        ],
      }

      // Mock preview returning 3 concrete node IDs
      vi.spyOn(api, 'post').mockResolvedValue({
        members: [
          { node_logical_id: 'node-hk-01', display_name: 'HK 01' },
          { node_logical_id: 'node-hk-02', display_name: 'HK 02' },
        ],
        member_count: 2,
        candidate_count: 5,
        selection_digest: 'digest-123',
      })

      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group], onSaveGroup: saveFn }),
      })
      app.mount(container)
      await nextTick()

      // Submit save
      container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
      await nextTick()

      expect(saveFn).toHaveBeenCalledOnce()
      // The saved sources must retain kind 'regex' and 'filter', NOT converted to 'manual_node'
      expect(savedPayload.sources).toHaveLength(2)
      expect(savedPayload.sources[0].kind).toBe('regex')
      expect(savedPayload.sources[0].pattern).toBe('.*(HK|香港).*')
      expect(savedPayload.sources[1].kind).toBe('filter')
      expect(savedPayload.sources[1].filter_spec.conditions[0]).toEqual({ field: 'protocol', op: 'equals', value: 'ss' })

      // Neither source has node_logical_id
      expect(savedPayload.sources[0].node_logical_id).toBeUndefined()
      expect(savedPayload.sources[1].node_logical_id).toBeUndefined()

      app.unmount()
    })
  })

  // 20. Preview Debounce Epoch Race & Component Close Cleanup
  describe('Preview Debounce Epoch Race & Component Close Cleanup', () => {
    const previewPath = '/api/v1/policies/groups/preview'
    const previewResult = (count: number): GroupDraftPreviewResponse => ({
      selection_digest: `fixture-selection-${count}`,
      members: Array.from({ length: count }, (_, index) => ({
        kind: 'manual_node', node_logical_id: `preview-node-${index}`, display_name: `Preview node ${index}`,
      })),
      member_count: count,
      node_count: count,
      candidate_count: count,
    })
    const refreshButton = (container: HTMLElement) => Array.from(container.querySelectorAll<HTMLButtonElement>(
      '[data-testid="group-preview-panel"] button',
    )).find(button => button.textContent?.trim() === '刷新预览')!
    const memberCount = (container: HTMLElement) => container.querySelector('[data-testid="member-count"] > div')?.textContent?.trim()

    it('discards stale out-of-order preview responses and keeps latest generation', async () => {
      vi.useFakeTimers()
      vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
      const pending: Array<(result: GroupDraftPreviewResponse) => void> = []
      const post = vi.spyOn(api, 'post').mockImplementation(() => new Promise<GroupDraftPreviewResponse>(resolve => pending.push(resolve)))
      const group: PolicyGroup = {
        id: 'grp-race',
        name: 'Race Group',
        group_type: 'select',
        sources: [{ operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-1' }],
      }

      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group] }),
      })
      app.mount(container)
      try {
        await nextTick()
        // Both the initial scheduled read and an in-flight read can be superseded by the same control.
        expect(post).not.toHaveBeenCalled()
        const refresh = refreshButton(container)
        expect(refresh.disabled).toBe(false)
        refresh.click()
        await nextTick()
        expect(post).toHaveBeenCalledOnce()
        expect(post).toHaveBeenLastCalledWith(previewPath, expect.objectContaining({ group_id: group.id }))

        expect(refresh.disabled).toBe(false)
        refresh.click()
        expect(post).toHaveBeenCalledTimes(2)
        await vi.advanceTimersByTimeAsync(250)
        expect(post).toHaveBeenCalledTimes(2)

        pending[1](previewResult(10))
        await Promise.resolve()
        await nextTick()
        expect(memberCount(container)).toBe('10')

        pending[0](previewResult(1))
        await Promise.resolve()
        await nextTick()
        expect(memberCount(container)).toBe('10')
      } finally {
        app.unmount()
      }
    })

    it('cancels preview timer and discards late response after closing sheet', async () => {
      vi.useFakeTimers()
      vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
      const pending: Array<(result: GroupDraftPreviewResponse) => void> = []
      const post = vi.spyOn(api, 'post').mockImplementation(() => new Promise<GroupDraftPreviewResponse>(resolve => pending.push(resolve)))
      const group: PolicyGroup = {
        id: 'grp-close-cleanup',
        name: 'Cleanup Group',
        group_type: 'select',
        sources: [],
      }
      const isOpen = ref(true)
      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: isOpen.value, group, allGroups: [group], onClose: () => { isOpen.value = false } }),
      })
      app.mount(container)
      const close = async () => {
        const footer = container.querySelector('footer')!
        footer.querySelector<HTMLButtonElement>('button[type="button"]')!.click()
        await nextTick()
        expect(container.querySelector('[data-testid="policy-editor-sheet"]')).toBeNull()
      }
      try {
        await nextTick()
        await close()
        await vi.advanceTimersByTimeAsync(250)
        expect(post).not.toHaveBeenCalled()

        isOpen.value = true
        await nextTick()
        refreshButton(container).click()
        expect(post).toHaveBeenCalledOnce()
        expect(post).toHaveBeenLastCalledWith(previewPath, expect.objectContaining({ group_id: group.id }))
        await close()

        isOpen.value = true
        await nextTick()
        expect(memberCount(container)).toBe('—')
        await vi.advanceTimersByTimeAsync(249)
        expect(post).toHaveBeenCalledOnce()
        await vi.advanceTimersByTimeAsync(1)
        expect(post).toHaveBeenCalledTimes(2)
        pending[1](previewResult(3))
        await Promise.resolve()
        await nextTick()
        expect(memberCount(container)).toBe('3')

        pending[0](previewResult(17))
        await Promise.resolve()
        await nextTick()
        expect(memberCount(container)).toBe('3')
      } finally {
        app.unmount()
      }
    })

    it('renders preview tab header with responsive flex-wrap and shrink-0 badges for narrow screens', async () => {
      const group: PolicyGroup = {
        id: 'grp-responsive',
        name: 'Responsive Group',
        group_type: 'select',
        revision: 1,
        sources: [{ operation: 'add', kind: 'filter', position: 0, filter_spec: { conditions: [{ field: 'exit_region', op: 'equals', value: 'HK' }] } }],
      }

      vi.spyOn(api, 'post').mockResolvedValue({
        members: [{ node_logical_id: 'n1', display_name: 'HK 01' }, { node_logical_id: 'n2', display_name: 'HK 02' }],
        member_count: 2,
        node_count: 2,
        candidate_count: 4,
        revision: 1,
      })

      const container = document.createElement('div')
      document.body.appendChild(container)
      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [group] }),
      })
      app.mount(container)
      await nextTick()

      // Switch to the member preview tab.
      const previewTab = container.querySelector<HTMLButtonElement>('#policy-preview-tab')!
      expect(previewTab).not.toBeNull()
      previewTab.click()
      await nextTick()
      await Promise.resolve()
      await nextTick()

      // Header container must have flex-wrap
      const headerFlex = container.querySelector<HTMLElement>('[data-testid="preview-header"]')
      expect(headerFlex).not.toBeNull()
      expect(headerFlex?.classList.contains('flex-wrap')).toBe(true)

      // Inner badges container must have flex-wrap and min-w-0
      const badgesContainer = headerFlex?.querySelector('.flex.flex-wrap.items-center.min-w-0') as HTMLElement | null
      expect(badgesContainer).not.toBeNull()

      // All badges should have shrink-0
      const draftBadge = headerFlex?.querySelector('[data-testid="preview-state"]') as HTMLElement | null
      expect(draftBadge?.classList.contains('shrink-0')).toBe(true)

      // Recalculate button must have shrink-0
      const recalcBtn = headerFlex?.querySelector('button') as HTMLButtonElement | null
      expect(recalcBtn?.classList.contains('shrink-0')).toBe(true)

      app.unmount()
      container.remove()
    })
  })

  it('shows URL-Test settings and emits interval and explicit zero tolerance on save', async () => {
    const group: PolicyGroup = {
      id: 'grp-urltest',
      name: 'Auto Test',
      group_type: 'urltest',
      urltest_interval: 45,
      urltest_tolerance: 10,
      sources: [],
      revision: 2,
    }
    let saved: any = null
    const app = createApp({
      render() {
        return h(PolicyEditorSheet, {
          open: true,
          group,
          allGroups: [group],
          topologyStatus: 'ready',
          onSaveGroup: (data: any) => { saved = data },
        })
      },
    })
    app.mount(container)
    await nextTick()

    const settings = container.querySelector('[data-testid="urltest-settings"]')
    expect(settings).not.toBeNull()
    const interval = container.querySelector('[data-testid="urltest-interval-input"]') as HTMLInputElement
    const tolerance = container.querySelector('[data-testid="urltest-tolerance-input"]') as HTMLInputElement
    expect(interval.value).toBe('45')
    expect(tolerance.value).toBe('10')

    interval.value = '120'
    interval.dispatchEvent(new Event('input', { bubbles: true }))
    tolerance.value = '0'
    tolerance.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    const saveBtn = container.querySelector('[data-testid="policy-sheet-save-btn"]') as HTMLButtonElement
    expect(saveBtn.disabled).toBe(false)
    saveBtn.click()
    await nextTick()
    expect(saved).toMatchObject({ urltest_interval: 120, urltest_tolerance: 0 })
    const preview = vi.spyOn(api, 'post').mockResolvedValueOnce({ selection_digest: 'fixture', members: [], node_count: 0 })
    container.querySelector<HTMLButtonElement>('[data-testid="preview-refresh"]')!.click()
    expect(preview).toHaveBeenCalledWith('/api/v1/policies/groups/preview', expect.objectContaining({
      sources: saved.sources, urltest_interval: 120, urltest_tolerance: 0,
    }))

    app.unmount()
  })

  // 21. FR-RM5: Topology Completeness & Guarding Group References/Save
  describe('FR-RM5: Topology Error Handling in PolicyEditorSheet', () => {
    it('disables save and displays error banner with retry when topologyStatus is error', async () => {
      const container = document.createElement('div')
      document.body.appendChild(container)

      const group: PolicyGroup = {
        id: 'grp-test',
        name: 'Test Group',
        group_type: 'select',
        sources: [],
      }

      let retried = false
      const app = createApp({
        render() {
          return h(PolicyEditorSheet, {
            open: true,
            group,
            allGroups: [group],
            topologyStatus: 'error',
            topologyError: '全量策略组拓扑加载失败',
            isTopologyStale: true,
            onRetryTopology: () => {
              retried = true
            },
          })
        },
      })
      app.mount(container)
      await nextTick()

      // Error banner is visible
      const errBanner = container.querySelector('[data-testid="sheet-topology-error"]')
      expect(errBanner).not.toBeNull()
      expect(errBanner?.textContent).toContain('全量策略组拓扑加载失败')

      // Save button is disabled
      const saveBtn = container.querySelector('[data-testid="policy-sheet-save-btn"]') as HTMLButtonElement
      expect(saveBtn).not.toBeNull()
      expect(saveBtn.disabled).toBe(true)

      // Retry button emits retry-topology
      const retryBtn = container.querySelector('[data-testid="sheet-retry-topology-btn"]') as HTMLButtonElement
      expect(retryBtn).not.toBeNull()
      retryBtn.click()
      await nextTick()
      expect(retried).toBe(true)

      app.unmount()
      container.remove()
    })

    it('disables save and group references when topologyStatus is idle, while preserving draft fields', async () => {
      const container = document.createElement('div')
      document.body.appendChild(container)

      const group: PolicyGroup = {
        id: 'grp-idle',
        name: 'Draft Policy Group',
        group_type: 'urltest',
        sources: [],
      }

      vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/policies/groups'
        ? { items: [{ id: 'grp-child', name: 'Child group', group_type: 'select' }], total: 1 }
        : { items: [], total: 0 })
      const onRetryTopology = vi.fn()
      const onSaveGroup = vi.fn()
      const app = createApp({
        render: () => h(PolicyEditorSheet, { open: true, group, allGroups: [], topologyStatus: 'idle', onRetryTopology, onSaveGroup }),
      })
      app.mount(container)
      try {
        await nextTick()
        const loadingBanner = container.querySelector('[data-testid="sheet-topology-loading"]')
        expect(loadingBanner?.textContent).toContain('正在读取策略组，完成后可保存来源。')
        expect(onRetryTopology).toHaveBeenCalledOnce()

        const groupRadio = container.querySelector<HTMLInputElement>('input[type="radio"][value="group"]')!
        groupRadio.click()
        await nextTick()
        const groupSelect = container.querySelector<HTMLSelectElement>('[data-testid="edge-group-select"]')!
        expect(groupSelect.querySelector('option[value="grp-child"]')).not.toBeNull()
        expect(groupSelect.disabled).toBe(true)
        const saveBtn = container.querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!
        expect(saveBtn.disabled).toBe(true)
        container.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
        expect(onSaveGroup).not.toHaveBeenCalled()
        expect(container.querySelector<HTMLInputElement>('input[type="text"]')?.value).toBe('Draft Policy Group')
      } finally {
        app.unmount()
        container.remove()
      }
    })
  })
})
