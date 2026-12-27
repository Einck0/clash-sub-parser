import { describe, expect, it } from 'vitest'
import {
  cleanConditions,
  groupBody,
  newGroup,
  previewBody,
  type Condition,
  type Group,
  type Source,
} from './model'

const savedGroup = (overrides: Partial<Group> = {}): Group => ({
  id: 'group-saved',
  name: 'Proxy',
  group_type: 'select',
  position: 4,
  revision: 12,
  inherit_global_filter: true,
  empty_fallback_pass: false,
  sources: [],
  ...overrides,
}) as Group

const source = (overrides: Partial<Source>): Source => ({
  kind: 'manual_node',
  operation: 'add',
  ...overrides,
}) as Source

describe('policy model payloads', () => {
  it('creates a new select group without pretending it is persisted', () => {
    expect(newGroup()).toMatchObject({
      id: '',
      group_type: 'select',
      sources: [],
    })
    expect(newGroup()).not.toHaveProperty('expected_revision')
  })

  it('reindexes source positions in the user-visible order and omits graph-only fields', () => {
    const group = Object.assign(savedGroup({
      sources: [
        source({ id: 'second', position: 99, kind: 'regex', operation: 'remove', pattern: 'hk-' }),
        source({ id: 'first', position: 7, kind: 'manual_node', node_logical_id: 'node-hk' }),
      ],
    }), {
      edges: [{ id: 'edge-1' }],
      node_filter: { conditions: [{ field: 'protocol', op: 'equals', value: 'ss' }] },
    }) as Group

    const body = groupBody(group) as Record<string, unknown>
    expect(body).toMatchObject({ expected_revision: 12 })
    expect(body).not.toHaveProperty('edges')
    expect(body).not.toHaveProperty('node_filter')
    expect(body.sources).toEqual([
      { id: 'second', position: 0, kind: 'regex', operation: 'remove', pattern: 'hk-' },
      { id: 'first', position: 1, kind: 'manual_node', operation: 'add', node_logical_id: 'node-hk' },
    ])
    expect(group.sources[0].position).toBe(99)
    expect(group.sources[1].position).toBe(7)
  })

  it('only carries URL-test parameters for URL-test groups', () => {
    const regular = groupBody(savedGroup({
      urltest_interval: 30,
      urltest_tolerance: 10,
    })) as Record<string, unknown>
    expect(regular).not.toHaveProperty('urltest_interval')
    expect(regular).not.toHaveProperty('urltest_tolerance')

    const urltest = groupBody(savedGroup({
      group_type: 'urltest',
      urltest_interval: 0,
      urltest_tolerance: 25,
    })) as Record<string, unknown>
    expect(urltest).toMatchObject({ urltest_interval: 0, urltest_tolerance: 25 })
  })

  it('builds a preview with the saved group identity and revision, but never its position', () => {
    const body = previewBody(savedGroup({
      position: 19,
      sources: [source({ id: 's-1', kind: 'typed_builtin', builtin_name: 'DIRECT' })],
    })) as Record<string, unknown>

    expect(body).toMatchObject({ group_id: 'group-saved', expected_revision: 12 })
    expect(body).not.toHaveProperty('position')
    expect(body.sources).toEqual([
      { id: 's-1', position: 0, kind: 'typed_builtin', operation: 'add', builtin_name: 'DIRECT' },
    ])
  })

  it('round-trips every source kind and preserves add/remove/re-add ordering', () => {
    const sources: Source[] = [
      source({ id: 'manual-remove', kind: 'manual_node', operation: 'remove', node_logical_id: 'node-1' }),
      source({ id: 'manual-readd', kind: 'manual_node', operation: 'add', node_logical_id: 'node-1' }),
      source({ id: 'group-ref', kind: 'group_ref', target_group_id: 'group-child' }),
      source({ id: 'group-nodes', kind: 'group_nodes', target_group_id: 'group-child', pattern: '^HK-' }),
      source({ id: 'regex', kind: 'regex', pattern: 'residential' }),
      source({
        id: 'filter',
        kind: 'filter',
        filter_spec: {
          conditions: [
            { field: 'protocol', op: 'in', values: ['ss', 'trojan'] },
            { field: 'network_class', op: 'not_in', values: ['datacenter', 'unknown'] },
            { field: 'ip_risk_score', op: 'lte', value: '0' },
          ],
        },
      }),
      source({ id: 'builtin-remove', kind: 'typed_builtin', operation: 'remove', builtin_name: 'DIRECT' }),
      source({ id: 'builtin-readd', kind: 'typed_builtin', operation: 'add', builtin_name: 'DIRECT' }),
    ]

    const body = groupBody(savedGroup({ sources })) as Record<string, unknown>
    expect((body.sources as Source[]).map((item) => `${item.kind}:${item.operation}:${item.id}`)).toEqual([
      'manual_node:remove:manual-remove',
      'manual_node:add:manual-readd',
      'group_ref:add:group-ref',
      'group_nodes:add:group-nodes',
      'regex:add:regex',
      'filter:add:filter',
      'typed_builtin:remove:builtin-remove',
      'typed_builtin:add:builtin-readd',
    ])
    expect((body.sources as Source[]).map((item) => item.position)).toEqual([0, 1, 2, 3, 4, 5, 6, 7])
    expect(body).not.toHaveProperty('edges')
    expect(body).not.toHaveProperty('node_filter')
  })
})

describe('cleanConditions', () => {
  it('deduplicates set values stably, removes empty sets, and strips scalar values from sets', () => {
    const rows: Condition[] = [
      { field: 'protocol', op: 'in', values: ['trojan', 'ss', 'trojan'], value: 'stale' } as Condition,
      { field: 'network_class', op: 'not_in', values: [] } as Condition,
      { field: 'exit_region', op: 'in', values: ['JP', 'US', 'JP'] } as Condition,
    ]
    const before = structuredClone(rows)

    const cleaned = cleanConditions(rows)

    expect(cleaned).toEqual([
      { field: 'protocol', op: 'in', values: ['trojan', 'ss'] },
      { field: 'exit_region', op: 'in', values: ['JP', 'US'] },
    ])
    expect(rows).toEqual(before)
  })

  it('keeps scalar conditions, including the meaningful string value "0"', () => {
    const rows = [
      { field: 'ip_risk_score', op: 'lte', value: '0' },
      { field: 'display_name', op: 'contains', value: '' },
    ] as Condition[]

    expect(cleanConditions(rows)).toEqual([
      { field: 'ip_risk_score', op: 'lte', value: '0' },
      { field: 'display_name', op: 'contains', value: '' },
    ])
  })
})
