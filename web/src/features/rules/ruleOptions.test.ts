import { describe, expect, it } from 'vitest'
import { canEditNoResolve, hasNoResolve, setNoResolve } from './ruleModel'

describe('no-resolve edits only known top-level option positions', () => {
  it('does not interpret the matching value as an option', () => {
    const value = 'DOMAIN-SUFFIX,no-resolve'
    expect(hasNoResolve(value)).toBe(false)
    expect(canEditNoResolve(value)).toBe(false)
    expect(setNoResolve(value, false)).toBe(value)
    expect(setNoResolve(value, true)).toBe(value)
    const set = 'RULE-SET,no-resolve'
    expect(hasNoResolve(set)).toBe(false)
    expect(setNoResolve(set, true)).toBe('RULE-SET,no-resolve,no-resolve')
    expect(setNoResolve('RULE-SET,no-resolve,no-resolve', false)).toBe(set)
  })
  it.each(['IP-CIDR,10.0.0.0/8', 'IP-CIDR6,2001:db8::/32', 'GEOIP,CN', 'RULE-SET,private'])('toggles a real option on %s without altering the value', expression => {
    expect(canEditNoResolve(expression)).toBe(true)
    const withOption = setNoResolve(expression, true)
    expect(hasNoResolve(withOption)).toBe(true)
    expect(setNoResolve(withOption, true)).toBe(withOption)
    expect(setNoResolve(withOption, false)).toBe(expression)
  })
  it('retains whitespace and unrelated option tokens byte-for-byte', () => {
    const expression = 'RULE-SET,  my-set  , extended-matching , No-Resolve , another-flag '
    expect(setNoResolve(expression, false)).toBe('RULE-SET,  my-set  , extended-matching , another-flag ')
    expect(setNoResolve(expression, true)).toBe(expression)
  })
  it.each([
    'AND,((IP-CIDR,10.0.0.0/8,no-resolve),(DOMAIN-SUFFIX,example.com))',
    'DOMAIN-REGEX,^(no-resolve|a,b)$',
    'FUTURE-TYPE,value,no-resolve',
    'RULE-SET,"value,with,commas",no-resolve',
    'RULE-SET,(nested,value),no-resolve',
    'MATCH',
  ])('preserves unsupported or compound text untouched: %s', expression => {
    expect(canEditNoResolve(expression)).toBe(false)
    expect(setNoResolve(expression, true)).toBe(expression)
    expect(setNoResolve(expression, false)).toBe(expression)
  })
})
