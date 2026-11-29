// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import {
  DNS_COMMON_FIELDS,
  DNS_RESOLVER_FIELDS,
  DNS_BEHAVIOR_FIELDS,
  DNS_ADVANCED_GROUPS,
  ALL_KNOWN_KEYS,
  getUnknownKeys,
  getBoolDisplayState,
  isFieldConfigured,
  countGroupConfigured,
  matchesDnsField,
} from './dnsFields'

describe('dnsFields configuration and helpers', () => {
  it('covers all 19 functional DNS keys plus enable in ALL_KNOWN_KEYS', () => {
    expect(ALL_KNOWN_KEYS).toContain('enable')
    expect(ALL_KNOWN_KEYS).toContain('nameserver')
    expect(ALL_KNOWN_KEYS).toContain('enhanced-mode')
    expect(ALL_KNOWN_KEYS).toContain('ipv6')
    expect(ALL_KNOWN_KEYS).toContain('default-nameserver')
    expect(ALL_KNOWN_KEYS).toContain('proxy-server-nameserver')
    expect(ALL_KNOWN_KEYS).toContain('direct-nameserver')
    expect(ALL_KNOWN_KEYS).toContain('listen')
    expect(ALL_KNOWN_KEYS).toContain('respect-rules')
    expect(ALL_KNOWN_KEYS).toContain('direct-nameserver-follow-policy')
    expect(ALL_KNOWN_KEYS).toContain('prefer-h3')
    expect(ALL_KNOWN_KEYS).toContain('fake-ip-range')
    expect(ALL_KNOWN_KEYS).toContain('fake-ip-filter')
    expect(ALL_KNOWN_KEYS).toContain('cache-algorithm')
    expect(ALL_KNOWN_KEYS).toContain('fallback')
    expect(ALL_KNOWN_KEYS).toContain('nameserver-policy')
    expect(ALL_KNOWN_KEYS).toContain('fallback-filter')
    expect(ALL_KNOWN_KEYS).toContain('proxy-server-nameserver-policy')
    expect(ALL_KNOWN_KEYS).toContain('use-hosts')
    expect(ALL_KNOWN_KEYS).toContain('use-system-hosts')
    expect(ALL_KNOWN_KEYS.length).toBe(20)
  })

  it('finds fields by user-facing label, key, and description', () => {
    expect(matchesDnsField(DNS_COMMON_FIELDS[0], 'nameserver')).toBe(true)
    expect(matchesDnsField(DNS_COMMON_FIELDS[0], 'Primary')).toBe(true)
    expect(matchesDnsField(DNS_COMMON_FIELDS[0], 'DoH')).toBe(true)
    expect(matchesDnsField(DNS_COMMON_FIELDS[0], 'unrelated')).toBe(false)
    expect(matchesDnsField(DNS_COMMON_FIELDS[0], '   ')).toBe(true)
  })

  it('keeps the five resolver roles visible before client behavior and advanced policies', () => {
    expect(DNS_RESOLVER_FIELDS.map((f) => f.key)).toEqual([
      'nameserver',
      'default-nameserver',
      'proxy-server-nameserver',
      'direct-nameserver',
      'fallback',
    ])
    expect(DNS_BEHAVIOR_FIELDS.map((f) => f.key)).toEqual([
      'enhanced-mode',
      'fake-ip-range',
      'fake-ip-filter',
      'ipv6',
      'listen',
    ])
    expect(DNS_COMMON_FIELDS).toEqual([...DNS_RESOLVER_FIELDS, ...DNS_BEHAVIOR_FIELDS])
    expect(DNS_ADVANCED_GROUPS.map((g) => g.id)).toEqual([
      'routing-policy',
      'switches-hosts',
    ])
    const keys = [...DNS_COMMON_FIELDS, ...DNS_ADVANCED_GROUPS.flatMap((group) => group.fields)].map((field) => field.key)
    expect(new Set(keys).size).toBe(19)
    expect(keys.length).toBe(19)
  })

  it('detects unknown / custom fields without discarding them', () => {
    const draft: Record<string, unknown> = {
      nameserver: ['1.1.1.1'],
      'custom-upstream': 'https://custom.dns/query',
      'x-extra-profile': { enabled: true },
    }
    const unknown = getUnknownKeys(draft)
    expect(unknown).toEqual(['custom-upstream', 'x-extra-profile'])
  })

  it('tri-state getBoolDisplayState distinguishes unspecified from false and true', () => {
    expect(getBoolDisplayState({}, 'ipv6')).toBe('unspecified')
    expect(getBoolDisplayState({ ipv6: undefined }, 'ipv6')).toBe('unspecified')
    expect(getBoolDisplayState({ ipv6: null }, 'ipv6')).toBe('unspecified')
    expect(getBoolDisplayState({ ipv6: true }, 'ipv6')).toBe('true')
    expect(getBoolDisplayState({ ipv6: false }, 'ipv6')).toBe('false')
    expect(getBoolDisplayState({ ipv6: 'unexpected-string' }, 'ipv6')).toBe('custom')
  })

  it('accurately counts configured fields in an advanced group', () => {
    const policyGroup = DNS_ADVANCED_GROUPS.find((g) => g.id === 'routing-policy')!
    expect(countGroupConfigured({}, policyGroup)).toBe(0)

    const draft: Record<string, unknown> = {
      'nameserver-policy': { '+.example': 'system' },
      'proxy-server-nameserver-policy': {}, // explicitly empty mapping is configured
    }
    expect(countGroupConfigured(draft, policyGroup)).toBe(2)
  })

  it('handles field configuration presence checks for various types including yaml-mapping', () => {
    expect(isFieldConfigured({ nameserver: ['1.1.1.1'] }, 'nameserver', 'list')).toBe(true)
    expect(isFieldConfigured({ nameserver: [] }, 'nameserver', 'list')).toBe(true)
    expect(isFieldConfigured({ listen: '0.0.0.0:1053' }, 'listen', 'scalar-text')).toBe(true)
    expect(isFieldConfigured({ listen: '   ' }, 'listen', 'scalar-text')).toBe(true)
    expect(isFieldConfigured({ 'cache-algorithm': 'arc' }, 'cache-algorithm', 'scalar-select')).toBe(true)
    expect(isFieldConfigured({ 'cache-algorithm': '' }, 'cache-algorithm', 'scalar-select')).toBe(true)
    expect(isFieldConfigured({ ipv6: false }, 'ipv6', 'bool')).toBe(true)
    expect(isFieldConfigured({}, 'ipv6', 'bool')).toBe(false)
    expect(isFieldConfigured({ 'nameserver-policy': { 'geosite:cn': '223.5.5.5' } }, 'nameserver-policy', 'yaml-mapping')).toBe(true)
    expect(isFieldConfigured({ 'nameserver-policy': {} }, 'nameserver-policy', 'yaml-mapping')).toBe(true)
    expect(isFieldConfigured({}, 'nameserver-policy', 'yaml-mapping')).toBe(false)
  })
})
