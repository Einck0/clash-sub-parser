import { describe, expect, it } from 'vitest'
import { editSource, emptySource, sourceEntries, sourcePage, sourcePayload, sourceRecord, suggestedName, userQuota } from './model'
const fixture = () => ({ id: 'source-a', revision: 'rev-a', name: 'Synthetic source', enabled: true, is_primary: false, source_url_secret_ref: 'https://secret.invalid/?token=synthetic', refresh_policy: { interval_seconds: 3600, timeout_seconds: 15, max_response_bytes: 100000, user_agent_policy: 'custom-agent', fetch_proxy_ref: 'proxy-ref' }, config: { auto_test: true, rename_rules: [{ pattern: '^x', replace: 'y' }], filter_rules: [{ type: 'exclude', pattern: 'notice' }], target_groups: ['second','first'], probe_policy: { mode: 'custom', interval_seconds: 600 } } })
describe('source contracts and drafts', () => {
  it('strips the saved source secret and omits a blank edited URL while retaining transport and policy fields', () => {
    const source = sourceRecord(fixture()); expect(source).not.toHaveProperty('source_url_secret_ref')
    const draft = editSource(source); expect(draft.source_url_secret_ref).toBe('')
    const payload = sourcePayload(draft,true); expect(payload).not.toHaveProperty('source_url_secret_ref')
    expect(payload.refresh_policy).toEqual(fixture().refresh_policy); expect(payload.config).toMatchObject(fixture().config)
    draft.source_url_secret_ref = ' https://replacement.invalid/test '; expect(sourcePayload(draft,true).source_url_secret_ref).toBe('https://replacement.invalid/test')
    expect(sourcePayload(emptySource(),false)).toHaveProperty('source_url_secret_ref')
  })
  it('suggests the second-last host label without treating it as a forced name', () => {
    expect(suggestedName('https://sub.example.test/path?secret=synthetic')).toBe('example')
    expect(suggestedName('not a url')).toBe('')
  })
  it('preserves applied snapshot separately from failed last attempt', () => {
    const page = sourcePage({ items: [{ ...fixture(), applied_snapshot: { fetch_id: 'applied',outcome: 'success',valid_count: 8 }, last_attempt: { fetch_id: 'failed',outcome: 'failed',valid_count: 0 } }],total: 1,page: 1,page_size: 20 })
    expect(page.items[0]?.applied_snapshot?.fetch_id).toBe('applied'); expect(page.items[0]?.last_attempt?.outcome).toBe('failed')
    expect(() => sourcePage({ items: [],total: undefined })).toThrow()
  })
  it('validates source identity on entries and distinguishes missing usage from zero', () => {
    expect(() => sourceEntries({ items: [{ entry_id: 'entry',subscription_id: 'another',name: 'x',effective_kind: 'proxy' }] },'source-a')).toThrow()
    expect(userQuota('upload=0; download=0; total=100')).toMatchObject({ used: 0,remaining: 100,total: 100 })
    expect(userQuota()).toMatchObject({ used: undefined,remaining: undefined })
  })
})
