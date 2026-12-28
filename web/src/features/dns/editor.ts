import { computed, ref, shallowRef, watch } from 'vue'
import { api, ApiError, errorText } from '@/api/client'
import { t } from '@/locale'
import { inspectFilter } from './filter'
import { bytes, changes, effective, explain, parse, print, same, type Document, type Value } from './document'

export interface Probe {
  state: string
  source: string
  settings_revision: number
  generation: string | null
  node_source: string
  bootstrap_source: string
  diagnostics: { code: string; field: string }[]
  active_fields: string[]
  export_only_fields: string[]
  target_resolution: string
}
interface Checked {
  raw_yaml: string
  config: Record<string, unknown>
  probe: Probe
}
export interface Settings extends Checked {
  enabled: boolean
  revision: number
  updated_at: string | null
  source: string
}
export interface Conflict {
  remote: Settings
  keys: string[]
  baseline: Document
  local: Document
  latest: Document
}
type Side = 'local' | 'remote'
type Version = Pick<Settings, 'revision' | 'source' | 'enabled' | 'raw_yaml'>
type Write =
  | { kind: 'sending' | 'uncertain' | 'unchanged'; expected: Version }
  | { kind: 'submitted'; receipt: Settings }
const url = '/api/v1/settings/dns'
const snapshot = (s: Settings) => effective(s.raw_yaml, s.enabled)
const sameVersion = (a: Version, b: Version) => a.source === b.source && a.revision === b.revision &&
  a.enabled === b.enabled && a.raw_yaml === b.raw_yaml

// JSON decoding alone does not make an empty or partial response a receipt.
function validDocument(s: Checked) {
  return typeof s?.raw_yaml === 'string' && !!s.raw_yaml.trim() &&
    !!s.config && typeof s.config === 'object' && !Array.isArray(s.config) &&
    typeof s.probe?.state === 'string' && typeof s.probe.source === 'string' &&
    Array.isArray(s.probe.active_fields) && Array.isArray(s.probe.export_only_fields) &&
    Array.isArray(s.probe.diagnostics) && s.probe.diagnostics.every(d => typeof d?.code === 'string' && typeof d.field === 'string')
}
function validSettings(s: Settings) {
  return validDocument(s) && typeof s.enabled === 'boolean' && Number.isSafeInteger(s.revision) &&
    (s.source === 'saved' ? s.revision > 0 : s.source === 'default' && s.revision === 0) &&
    (s.updated_at === null || typeof s.updated_at === 'string')
}
const invalidResponse = () => new ApiError(200, 'invalid_response', 'Invalid DNS response')

export function createEditor() {
  const base = shallowRef<Settings>()
  const enabled = ref(false)
  const raw = ref('')
  const preview = shallowRef<Checked>()
  const conflict = shallowRef<Conflict>()
  const conflictPending = ref(false)
  const write = shallowRef<Write>()
  const committed = computed(() => write.value?.kind === 'submitted' ? write.value.receipt : undefined)
  const unchanged = computed(() => write.value?.kind === 'unchanged')
  const sending = computed(() => write.value?.kind === 'sending')
  const pending = computed(() => !!write.value && !sending.value)
  const busy = ref(false)
  const validating = ref(false)
  const locked = computed(() => busy.value || pending.value || conflictPending.value || !!conflict.value)
  const dirty = computed(() => !!base.value && (!!write.value || !!conflict.value || conflictPending.value || raw.value !== base.value.raw_yaml || enabled.value !== base.value.enabled))
  const failure = shallowRef<unknown>()
  const confirmed = ref(false)
  const matched = ref(false)
  const parsed = computed(() => {
    try { return { doc: parse(raw.value) } }
    catch (error) { return { error } }
  })
  const doc = computed(() => parsed.value.doc)
  const baseline = computed(() => {
    try { return base.value && snapshot(base.value) }
    catch { return undefined }
  })
  const findings = computed(() => doc.value ? inspectFilter(doc.value, baseline.value ?? new Map()) : [])
  const filterError = computed(() => findings.value.find(row => row.blocking)?.message)
  const issue = computed(() => {
    if (!base.value) return ''
    if (!doc.value) return explain(parsed.value.error)
    if (bytes(JSON.stringify(payload())) > 131072) return t('请求正文超过 128 KiB。', 'Request body exceeds 128 KiB.')
    return ''
  })
  const mismatch = computed(() => {
    if (!preview.value) return ''
    if (bytes(preview.value.raw_yaml) > 65536) return t('规范化后超过 64 KiB，保存后将无法读取。请先精简文档。', 'Normalized YAML exceeds 64 KiB and could not be read back. Shorten the document first.')
    return ''
  })
  const error = computed(() => mismatch.value || (failure.value ? errorText(failure.value) : ''))
  const delta = computed(() => {
    if (!baseline.value || !doc.value) return []
    const before = baseline.value
    const after = new Map(doc.value).set('enable', enabled.value)
    return changes(before, after).map(key => ({ key, before: before.get(key), after: after.get(key) }))
  })
  let epoch = 0
  function invalidate() {
    epoch++
    validating.value = false
    preview.value = undefined
    failure.value = undefined
    confirmed.value = false
    matched.value = false
  }
  watch([raw, enabled, base], invalidate, { flush: 'sync' })

  function adopt(s: Settings) {
    invalidate()
    base.value = s
    raw.value = s.raw_yaml
    enabled.value = s.enabled
    conflictPending.value = false
    conflict.value = undefined
    write.value = undefined
  }
  function reset() {
    if (base.value && !locked.value) adopt(base.value)
  }
  async function load() {
    if (locked.value || dirty.value) return
    const version = ++epoch
    busy.value = true
    failure.value = undefined
    try {
      const settings = await api.get<Settings>(url)
      if (!validSettings(settings)) throw invalidResponse()
      if (version === epoch) adopt(settings)
    } catch (e) { if (version === epoch) failure.value = e }
    finally { busy.value = false }
  }
  function patch(key: string, value?: Value) {
    const current = doc.value?.get(key)
    if (!doc.value || locked.value || same(current, value)) return
    const next = new Map(doc.value)
    if (value === undefined) next.delete(key)
    else next.set(key, value)
    if (next.has('enable')) next.set('enable', enabled.value)
    raw.value = print(next)
  }
  function payload() {
    return { enabled: enabled.value, raw_yaml: raw.value, expected_revision: base.value?.revision }
  }
  async function validate() {
    if (!base.value || locked.value || issue.value || filterError.value) return false
    invalidate()
    const version = epoch
    validating.value = true
    try {
      const checked = await api.post<Checked>(url + '/validate', { enabled: enabled.value, raw_yaml: raw.value })
      if (version !== epoch) return false
      if (!validDocument(checked)) throw invalidResponse()
      preview.value = checked
      return !mismatch.value
    } catch (e) {
      if (version === epoch) failure.value = e
      return false
    } finally { if (version === epoch) validating.value = false }
  }

  // Keep ordered maps atomic. A change in pair order is a change in resolver behavior.
  function compare(remote: Settings) {
    const baseline = snapshot(base.value!)
    const local = effective(raw.value, enabled.value)
    const latest = snapshot(remote)
    const keys = changes(baseline, local).filter(k => !same(latest.get(k), baseline.get(k)) && !same(local.get(k), latest.get(k)))
    conflict.value = { remote, keys, baseline, local, latest }
    write.value = undefined
    conflictPending.value = false
    invalidate()
  }
  async function merge(choices: Map<string, Side>) {
    const c = conflict.value
    if (busy.value || !c || c.keys.some(k => !choices.has(k))) return
    const result = new Map(c.latest)
    for (const k of changes(c.baseline, c.local)) {
      if (c.keys.includes(k) && choices.get(k) !== 'local') continue
      if (c.local.has(k)) result.set(k, c.local.get(k)!)
      else result.delete(k)
    }
    adopt(c.remote)
    enabled.value = result.get('enable') === true
    raw.value = changes(c.latest, result).length ? print(result) : c.remote.raw_yaml
    await validate()
  }
  function resumeEditing() {
    if (busy.value || !unchanged.value) return
    write.value = undefined
    invalidate() // The next save needs fresh validation and the original CAS revision.
  }
  async function readBack() {
    if (busy.value || (!pending.value && !conflictPending.value)) return
    busy.value = true
    failure.value = undefined
    const attempt = write.value
    // A new read supersedes the previous observation, even if this one fails.
    if (attempt?.kind === 'unchanged') write.value = { ...attempt, kind: 'uncertain' }
    try {
      const remote = await api.get<Settings>(url, { signal: AbortSignal.timeout(15000) })
      if (!validSettings(remote)) throw invalidResponse()
      const baseline = base.value!
      const receipt = committed.value
      if (receipt && sameVersion(remote, receipt)) {
        adopt(remote)
        confirmed.value = true
      } else if (attempt && attempt.kind !== 'submitted' && sameVersion(remote, attempt.expected)) {
        // A matching revision without a receipt proves content, not authorship.
        adopt(remote)
        matched.value = true
      } else if (remote.revision > (receipt ?? baseline).revision) {
        compare(remote)
      } else if (attempt && attempt.kind !== 'submitted' && sameVersion(remote, baseline) && remote.updated_at === baseline.updated_at) {
        write.value = { ...attempt, kind: 'unchanged' }
      } else {
        // Old or contradictory reads must never unlock another PUT.
        throw invalidResponse()
      }
    } catch (e) { failure.value = e }
    finally { busy.value = false }
  }
  async function save() {
    if (!base.value || locked.value || validating.value || issue.value || filterError.value || (!dirty.value && base.value.source === 'saved')) return
    if (!preview.value && !(await validate())) return
    if (!preview.value || locked.value || mismatch.value) return
    const body = payload()
    const expected = { source: 'saved', revision: base.value.revision + 1, enabled: body.enabled, raw_yaml: preview.value.raw_yaml }
    busy.value = true
    failure.value = undefined
    write.value = { kind: 'sending', expected }
    try {
      const receipt = await api.put<Settings>(url, body, { signal: AbortSignal.timeout(15000) })
      write.value = validSettings(receipt) && sameVersion(receipt, expected)
        ? { kind: 'submitted', receipt }
        : { kind: 'uncertain', expected }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        write.value = undefined
        invalidate()
        conflictPending.value = true
      } else if (e instanceof ApiError && [400, 401, 403, 413, 422].includes(e.status)) {
        write.value = undefined
        invalidate()
        failure.value = e
      } else {
        write.value = { kind: 'uncertain', expected }
      }
    } finally { busy.value = false }
    await readBack()
  }
  return { base, raw, enabled, preview, conflict, sending, pending, conflictPending, committed, confirmed, matched, unchanged, resumeEditing,
    busy, validating, locked, dirty, doc, findings, filterError, issue, error, mismatch, delta, load, reset, patch, validate, save, merge, readBack, invalidate }
}
