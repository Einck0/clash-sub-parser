import { describe, expect, it } from 'vitest'
import { parseRule, ruleTypes, serializeRule, type Structured } from './expression'

const roundTrips: Array<[string, Structured]> = [
  ['DOMAIN-SUFFIX,example.com', { kind: 'DOMAIN-SUFFIX', value: 'example.com', noResolve: false }],
  ['DOMAIN,example.com', { kind: 'DOMAIN', value: 'example.com', noResolve: false }],
  ['DOMAIN-KEYWORD,video', { kind: 'DOMAIN-KEYWORD', value: 'video', noResolve: false }],
  ['IP-CIDR,192.0.2.0/24', { kind: 'IP-CIDR', value: '192.0.2.0/24', noResolve: false }],
  ['IP-CIDR6,2001:db8::/32', { kind: 'IP-CIDR6', value: '2001:db8::/32', noResolve: false }],
  ['SRC-IP-CIDR,192.0.2.1/32', { kind: 'SRC-IP-CIDR', value: '192.0.2.1/32', noResolve: false }],
  ['GEOIP,US,no-resolve', { kind: 'GEOIP', value: 'US', noResolve: true }],
  ['GEOSITE,category-bank-cn', { kind: 'GEOSITE', value: 'category-bank-cn', noResolve: false }],
  ['PROCESS-NAME,com.example.app', { kind: 'PROCESS-NAME', value: 'com.example.app', noResolve: false }],
  ['DST-PORT,443', { kind: 'DST-PORT', value: '443', noResolve: false }],
  ['SRC-PORT,1234', { kind: 'SRC-PORT', value: '1234', noResolve: false }],
  ['PORT,80', { kind: 'PORT', value: '80', noResolve: false }],
]

describe('rule expressions', () => {
  it.each(roundTrips)('parses and serializes the supported expression %s exactly', (expression, expected) => {
    expect(parseRule(expression)).toEqual(expected)
    expect(serializeRule(expected)).toBe(expression)
  })

  it.each([
    ['MATCH', { kind: 'MATCH', value: '', noResolve: false }],
    ['FINAL', { kind: 'FINAL', value: '', noResolve: false }],
  ] as Array<[string, Structured]>)('supports the no-value fallback %s', (expression, expected) => {
    expect(parseRule(expression)).toEqual(expected)
    expect(serializeRule(expected)).toBe(expression)
  })

  it('keeps domain no-resolve and unknown or complex forms raw', () => {
    expect(parseRule('DOMAIN,example.com,no-resolve')).toBeUndefined()
    expect(parseRule('RULE-SET,provider')).toBeUndefined()
    expect(parseRule('UNKNOWN,provider')).toBeUndefined()
    expect(parseRule('DOMAIN,(example.com)')).toBeUndefined()
  })

  it.each([
    'domain,example.com',
    ' DOMAIN,example.com',
    'DOMAIN, example.com',
    'DOMAIN,example.com ',
    'DOMAIN,example.com,NO-RESOLVE',
    'DOMAIN,example.com,extra',
  ])('does not structure noncanonical expression %s', (expression) => {
    expect(parseRule(expression)).toBeUndefined()
  })

  it('offers compiler rule types but keeps RULE-SET raw', () => {
    expect(ruleTypes).toEqual([
      'DOMAIN-SUFFIX', 'DOMAIN', 'DOMAIN-KEYWORD', 'IP-CIDR', 'IP-CIDR6',
      'SRC-IP-CIDR', 'GEOIP', 'GEOSITE', 'PROCESS-NAME', 'DST-PORT',
      'SRC-PORT', 'PORT', 'MATCH', 'FINAL',
    ])
    expect(ruleTypes).not.toContain('RULE-SET')
    expect(parseRule('RULE-SET,provider')).toBeUndefined()
  })

  it('serializes no-resolve only when the selected type allows it', () => {
    expect(serializeRule({ kind: 'IP-CIDR', value: '192.0.2.0/24', noResolve: true })).toBe('IP-CIDR,192.0.2.0/24,no-resolve')
    expect(serializeRule({ kind: 'GEOIP', value: 'US', noResolve: true })).toBe('GEOIP,US,no-resolve')
    expect(serializeRule({ kind: 'DOMAIN', value: 'example.com', noResolve: true })).toBe('DOMAIN,example.com')
    expect(serializeRule({ kind: 'MATCH', value: 'ignored', noResolve: true })).toBe('MATCH')
  })
})
