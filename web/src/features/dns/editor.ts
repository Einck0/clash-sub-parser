import { computed, ref, shallowRef } from 'vue'
import type { Api } from '../../shared/api/transport'
import { ApiError } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'
import type { DnsSettings, ValidatedDns, ProbeDNSStatus } from './dnsTypes'
import { PROBE_FIELDS, diagnosticKey } from './probeEvidence'
import { clone, compare, effective, equal, fieldDocument, mapping, merge, parse, parseMapping, projection, removeValue, setValue, stringify, type Choice, type Document } from './document'

const endpoint = '/api/v1/settings/dns'
export function checkedProbe(value: unknown): ProbeDNSStatus {
  const v = value as ProbeDNSStatus
  if (!v || !['not_started', 'pending', 'ready', 'invalid', 'unsupported', 'unavailable'].includes(v.state) ||
    !['default', 'saved', 'draft', 'unknown'].includes(v.source) || !Number.isInteger(v.settings_revision) || v.settings_revision < 0 ||
    (v.generation !== null && typeof v.generation !== 'string') || !Array.isArray(v.active_fields) || !Array.isArray(v.export_only_fields) ||
    [...v.active_fields, ...v.export_only_fields].some(x => typeof x !== 'string') || !Array.isArray(v.diagnostics) ||
    v.diagnostics.some(x => !x || typeof x.code !== 'string' || typeof x.field !== 'string')) throw new Error('invalid_response')
  return { state: v.state, source: v.source, settings_revision: v.settings_revision, generation: v.generation && /^[a-zA-Z0-9._:-]{1,160}$/.test(v.generation) ? v.generation : null,
    node_source: ['proxy-server-nameserver', 'nameserver', 'auto'].includes(v.node_source) ? v.node_source : 'auto', bootstrap_source: v.bootstrap_source === 'default-nameserver' ? 'default-nameserver' : 'auto', target_resolution: 'remote_except_l3',
    active_fields: v.active_fields.map(x => PROBE_FIELDS.has(x) ? x : 'raw_yaml'), export_only_fields: v.export_only_fields.map(x => PROBE_FIELDS.has(x) ? x : 'raw_yaml'), diagnostics: v.diagnostics.map(x => ({ code: diagnosticKey(x.code), field: PROBE_FIELDS.has(x.field) ? x.field : 'raw_yaml' })) }
}
export function checkedDns(value: unknown): DnsSettings {
  const v = value as DnsSettings
  if (!v || typeof v.enabled !== 'boolean' || typeof v.raw_yaml !== 'string' || !Number.isInteger(v.revision) || v.revision < 0 ||
    !mapping(v.config) || !['default', 'saved'].includes(v.source)) throw new Error('invalid_response')
  parse(v.raw_yaml, v.enabled) // config is an unordered display projection, never a YAML seed.
  return { ...clone(v), probe: checkedProbe(v.probe) }
}
function checkedValidation(value: unknown, enabled: boolean): ValidatedDns {
  const v = value as ValidatedDns
  if (!v || typeof v.raw_yaml !== 'string' || !mapping(v.config)) throw new Error('invalid_response')
  parse(v.raw_yaml, enabled)
  return { ...clone(v), probe: checkedProbe(v.probe) }
}
export function createDnsEditor(api: Api) {
  const saved = ref<DnsSettings | null>(null), server = ref<DnsSettings | null>(null)
  const draftDocument = shallowRef<Document | null>(null), enabled = ref(false), raw = ref(''), mode = ref<'visual' | 'raw'>('visual')
  const draft = computed(() => draftDocument.value ? projection(draftDocument.value) : {})
  const mapInputs = ref<Record<string, string>>({}), invalidMaps = ref<string[]>([]), listInputs = ref<Record<string, string>>({})
  const choices = ref<Record<string, Choice>>({}), conflict = ref(false), accepted = ref(false), preview = ref<ValidatedDns | null>(null)
  const busy = ref(false), error = ref(''), notice = ref('')
  let generation = 0, abort = new AbortController(), previewInput = '', acceptedInput = '', acceptedWrite: DnsSettings | null = null
  const document = computed(() => { try { return mode.value === 'raw' ? parse(raw.value, enabled.value) : draftDocument.value ? effective(draftDocument.value, enabled.value) : null } catch { return null } })
  const input = computed(() => JSON.stringify({ raw: raw.value, document: document.value ? stringify(document.value) : null, enabled: enabled.value, maps: mapInputs.value, lists: listInputs.value, mode: mode.value }))
  const incomplete = computed(() => invalidMaps.value.length > 0 || Object.values(listInputs.value).some(x => x.trim()))
  const dirty = computed(() => !!saved.value && (accepted.value || conflict.value || incomplete.value || !document.value || !equal(document.value, parse(saved.value.raw_yaml, saved.value.enabled))))
  const changes = computed(() => saved.value && document.value ? compare(parse(saved.value.raw_yaml, saved.value.enabled), document.value, server.value ? parse(server.value.raw_yaml, server.value.enabled) : undefined) : [])
  const unresolved = computed(() => {
    // Enumerating own keys tracks in-place choices from the page's v-model;
    // Object.hasOwn alone does not register a Vue reactive dependency.
    const selected = Object.keys(choices.value)
    return changes.value.some(c => c.kind === 'conflict' && !selected.includes(c.id))
  })
  const previewStale = computed(() => !!preview.value && previewInput !== input.value)
  function edited() { choices.value = {}; notice.value = '' }
  function accept(value: DnsSettings) {
    const ordered = parse(value.raw_yaml, value.enabled)
    saved.value = clone(value); draftDocument.value = ordered; raw.value = value.raw_yaml; enabled.value = value.enabled
    server.value = null; conflict.value = false; accepted.value = false; acceptedWrite = null
    mapInputs.value = {}; invalidMaps.value = []; listInputs.value = {}; choices.value = {}; preview.value = null
  }
  function setField(key: string, value: unknown) { if (draftDocument.value) draftDocument.value = setValue(draftDocument.value, key, value); edited() }
  function mappingText(key: string) {
    const value = draftDocument.value ? fieldDocument(draftDocument.value, key) : null
    return mapInputs.value[key] ?? (value ? stringify(value) : '')
  }
  function unset(key: string) {
    if (draftDocument.value) draftDocument.value = removeValue(draftDocument.value, key)
    delete mapInputs.value[key]; invalidMaps.value = invalidMaps.value.filter(x => x !== key); delete listInputs.value[key]; edited()
  }
  function setMapping(key: string, text: string) {
    mapInputs.value = { ...mapInputs.value, [key]: text }; edited()
    try { setField(key, parseMapping(text)); invalidMaps.value = invalidMaps.value.filter(x => x !== key) }
    catch { if (!invalidMaps.value.includes(key)) invalidMaps.value.push(key) }
  }
  const list = (key: string): string[] => Array.isArray(draft.value[key]) ? (draft.value[key] as unknown[]).map(String) : []
  function addList(key: string) {
    const items = (listInputs.value[key] ?? '').split(/\r?\n/).map(x => x.trim()).filter(Boolean)
    if (items.length) setField(key, [...list(key), ...items])
    listInputs.value[key] = ''
  }
  function moveList(key: string, index: number, step: number) {
    const items = list(key), to = index + step
    if (to < 0 || to >= items.length) return
    ;[items[index], items[to]] = [items[to]!, items[index]!]; setField(key, items)
  }
  function switchMode(next: 'visual' | 'raw') {
    if (next === mode.value) return
    if (incomplete.value) { error.value = 'incomplete'; return }
    try {
      if (next === 'visual') { draftDocument.value = parse(raw.value, enabled.value); mapInputs.value = {} }
      else if (draftDocument.value) raw.value = stringify(effective(draftDocument.value, enabled.value))
      mode.value = next; error.value = ''
    } catch { error.value = 'invalidYaml' }
  }
  async function operation(work: (current: () => boolean) => Promise<void>) {
    if (busy.value) return
    busy.value = true; error.value = ''; notice.value = ''
    const g = generation
    try { await work(() => generation === g) }
    catch (e) {
      if (g !== generation) return
      if (accepted.value) error.value = 'accepted'
      else if (e instanceof ApiError && e.status === 409) { conflict.value = true; error.value = 'conflict' }
      else error.value = e instanceof ApiError && e.status === 422 ? 'rejected' : 'failed'
    } finally { if (g === generation) busy.value = false }
  }
  const read = async () => checkedDns(await api.get(endpoint, { signal: abort.signal }))
  const validate = async (text: string, on: boolean) => checkedValidation(await api.post(`${endpoint}/validate`, { raw_yaml: text, enabled: on }, { signal: abort.signal }), on)
  async function load() { await operation(async current => { const value = await read(); if (current()) accept(value) }) }
  async function compareServer() { await operation(async current => { const value = await read(); if (current()) { server.value = value; choices.value = {}; conflict.value = true } }) }
  async function validateDraft() {
    if (incomplete.value) { error.value = 'incomplete'; return }
    await operation(async current => {
      const captured = input.value
      const value = await validate(mode.value === 'raw' ? raw.value : stringify(effective(draftDocument.value!, enabled.value)), enabled.value)
      if (current() && captured === input.value) { preview.value = value; previewInput = captured; notice.value = 'validated' }
    })
  }
  async function rebase() {
    if (!saved.value || !server.value || !document.value || unresolved.value || incomplete.value || accepted.value) return
    await operation(async current => {
      const captured = input.value, baseline = clone(server.value!), selected = clone(choices.value)
      const local = await validate(mode.value === 'raw' ? raw.value : stringify(effective(draftDocument.value!, enabled.value)), enabled.value)
      if (!current() || captured !== input.value) return
      const merged = merge(parse(saved.value!.raw_yaml, saved.value!.enabled), parse(local.raw_yaml, enabled.value), parse(baseline.raw_yaml, baseline.enabled), selected)
      const on = merged.get('enable') as boolean
      const normalized = await validate(stringify(merged), on)
      if (!current() || captured !== input.value) return
      saved.value = baseline; draftDocument.value = parse(normalized.raw_yaml, on); raw.value = normalized.raw_yaml; enabled.value = on
      server.value = null; conflict.value = false; choices.value = {}; mapInputs.value = {}; preview.value = null; notice.value = 'rebased'
    })
  }
  async function save() {
    if (!saved.value || conflict.value || accepted.value) return
    if (incomplete.value) { error.value = 'incomplete'; return }
    await operation(async current => {
      const captured = input.value, on = enabled.value, revision = saved.value!.revision
      const normalized = await validate(mode.value === 'raw' ? raw.value : stringify(effective(draftDocument.value!, on)), on)
      if (!current() || captured !== input.value) return
      let result: unknown
      try { result = await api.put(endpoint, { enabled: on, raw_yaml: normalized.raw_yaml, expected_revision: revision }, { signal: abort.signal }) }
      catch (e) {
        if (current() && classifyMutationFailure(e) === 'unknown') { accepted.value = true; acceptedInput = captured; acceptedWrite = null }
        throw e
      }
      if (!current()) return
      accepted.value = true // even a malformed success must never enable a second write
      acceptedInput = captured
      acceptedWrite = checkedDns(result)
      await confirmAccepted(current)
    })
  }
  async function confirmAccepted(current: () => boolean) {
    const value = await read()
    if (!current()) return
    if (acceptedWrite && (value.revision !== acceptedWrite.revision || !equal(parse(value.raw_yaml, value.enabled), parse(acceptedWrite.raw_yaml, acceptedWrite.enabled)) || value.enabled !== acceptedWrite.enabled)) {
      saved.value = clone(acceptedWrite); server.value = value; accepted.value = false; conflict.value = true; error.value = 'conflict'; return
    }
    if (!acceptedWrite) { server.value = value; notice.value = 'reviewAccepted'; return }
    if (input.value === acceptedInput) accept(value)
    else { saved.value = value; accepted.value = false; acceptedWrite = null }
    notice.value = 'saved'
  }
  function adoptServer() { if (accepted.value && server.value && !busy.value) { accept(server.value); notice.value = 'reconciled' } }
  async function confirmSave() { if (accepted.value) await operation(current => confirmAccepted(current)) }
  function clear() {
    generation++; abort.abort(); abort = new AbortController(); saved.value = null; server.value = null; draftDocument.value = null; raw.value = ''; enabled.value = false
    mapInputs.value = {}; invalidMaps.value = []; listInputs.value = {}; choices.value = {}; conflict.value = false; accepted.value = false; acceptedWrite = null; preview.value = null; busy.value = false; error.value = ''; notice.value = ''
  }
  return { saved, server, draft, enabled, raw, mode, mapInputs, invalidMaps, listInputs, choices, conflict, accepted, preview, busy, error, notice, document, incomplete, dirty, changes, unresolved, previewStale, edited, setField, mappingText, unset, setMapping, list, addList, moveList, switchMode, load, compareServer, validateDraft, rebase, save, confirmSave, adoptServer, clear }
}
