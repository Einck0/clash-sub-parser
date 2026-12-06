import { computed, ref } from 'vue'
import { ApiError, type Api } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'

export type Target = 'subscription' | 'node_group' | 'node'
export type Hop = 'node_group' | 'node'
export interface Binding { id: string; target_type: Target; target_id: string; dialer_type: Hop; dialer_id: string; enabled: boolean; sort_order: number; note: string; revision: number }
export interface Config { version: string; bindings: Binding[] }
export interface Option { id: string; name: string }
export interface Options { nodes: Option[]; groups: Option[]; subscriptions: Option[] }
export interface Diagnostic { code: string; severity?: string; reason?: string; excluded_count?: number }
export interface Effect { binding_id: string; target_count: number; chain_count: number; skip_count: number; overridden_count: number; chain_samples?: string[]; skip_samples?: string[]; diagnostics?: Diagnostic[] }
export interface Effects { version: string; effects: Effect[]; nodes: { logical_id: string; display_name: string; dialer_proxy?: string; chain_binding_id?: string; chain_source?: string }[] }
const endpoint = '/api/v1/proxy-chains'
const copy = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
export const emptyBinding = (): Binding => ({ id: '', target_type: 'subscription', target_id: '', dialer_type: 'node', dialer_id: '', enabled: true, sort_order: 0, note: '', revision: 0 })
export function checkBinding(v: Binding): Binding {
  if (!v || typeof v.id !== 'string' || !['subscription', 'node_group', 'node'].includes(v.target_type) || !['node', 'node_group'].includes(v.dialer_type) ||
    typeof v.target_id !== 'string' || typeof v.dialer_id !== 'string' || typeof v.enabled !== 'boolean' || !Number.isInteger(v.sort_order) || !Number.isInteger(v.revision) || typeof v.note !== 'string') throw new Error('invalid_response')
  return copy(v)
}
export function checkConfig(v: Config): Config {
  if (!v || typeof v.version !== 'string' || !v.version || !Array.isArray(v.bindings)) throw new Error('invalid_response')
  return { version: v.version, bindings: v.bindings.map(checkBinding) }
}
export function checkOptions(v: Options): Options {
  if (!v || [v.nodes, v.groups, v.subscriptions].some(xs => !Array.isArray(xs) || xs.some(x => !x || typeof x.id !== 'string' || typeof x.name !== 'string'))) throw new Error('invalid_response')
  return copy(v)
}
export function checkEffects(v: Effects): Effects {
  if (!v || typeof v.version !== 'string' || !Array.isArray(v.effects) || !Array.isArray(v.nodes) || v.effects.some(e => !e || typeof e.binding_id !== 'string' ||
    [e.target_count, e.chain_count, e.skip_count, e.overridden_count].some(n => !Number.isInteger(n) || n < 0) ||
    [e.chain_samples, e.skip_samples].some(xs => xs != null && (!Array.isArray(xs) || xs.some(x => typeof x !== 'string'))) ||
    (e.diagnostics != null && (!Array.isArray(e.diagnostics) || e.diagnostics.some(d => !d || typeof d.code !== 'string')))) ||
    v.nodes.some(n => !n || typeof n.logical_id !== 'string' || typeof n.display_name !== 'string')) throw new Error('invalid_response')
  return { version: v.version, effects: v.effects.map(e => ({ binding_id: e.binding_id, target_count: e.target_count, chain_count: e.chain_count, skip_count: e.skip_count, overridden_count: e.overridden_count,
    chain_samples: [...(e.chain_samples ?? [])], skip_samples: [...(e.skip_samples ?? [])], diagnostics: (e.diagnostics ?? []).map(d => ({ code: /^[a-z_]{1,80}$/.test(d.code) ? d.code : 'unknown', ...(['info', 'warning', 'error'].includes(d.severity ?? '') ? { severity: d.severity } : {}), ...(Number.isInteger(d.excluded_count) && d.excluded_count! >= 0 ? { excluded_count: d.excluded_count } : {}) })) })),
    nodes: v.nodes.map(n => ({ logical_id: n.logical_id, display_name: n.display_name, ...(typeof n.dialer_proxy === 'string' ? { dialer_proxy: n.dialer_proxy } : {}), ...(typeof n.chain_binding_id === 'string' ? { chain_binding_id: n.chain_binding_id } : {}), ...(typeof n.chain_source === 'string' ? { chain_source: n.chain_source } : {}) })) }
}
export function reference(type: Target | Hop, id: string, options: Options | null, verified: boolean) {
  const found = options?.[type === 'subscription' ? 'subscriptions' : type === 'node_group' ? 'groups' : 'nodes'].find(x => x.id === id)
  return { name: found?.name || id, state: !verified ? 'unverified' : found ? 'available' : 'missing' }
}
export function createChainDesk(api: Api) {
  const config = ref<Config | null>(null), options = ref<Options | null>(null), effects = ref<Effects | null>(null), preview = ref<Effects | null>(null)
  const loading = ref(false), optionsLoading = ref(false), effectsLoading = ref(false), busy = ref(false)
  const error = ref(''), optionsError = ref(''), effectsError = ref(''), notice = ref(''), errorCode = ref('')
  const draft = ref<Binding | null>(null), baseline = ref<Binding | null>(null), draftVersion = ref(''), compareCopy = ref<Config | null>(null)
  const conflict = ref(false), accepted = ref(false)
  let sequence = 0, configRead = 0, controller = new AbortController(), previewKey = '', pendingVersion = '', pendingId = '', pendingDelete = false, pendingInput = ''
  const draftKey = computed(() => JSON.stringify(draft.value))
  const dirty = computed(() => accepted.value || conflict.value || (!!draft.value && (!baseline.value || draftKey.value !== JSON.stringify(baseline.value))))
  const previewStale = computed(() => !!preview.value && (previewKey !== draftKey.value || preview.value.version !== config.value?.version || preview.value.version !== draftVersion.value))
  const effectsStale = computed(() => !!effects.value && effects.value.version !== config.value?.version)
  const optionsVerified = computed(() => options.value !== null && !optionsError.value && !optionsLoading.value)
  function current(g: number) { return sequence === g }
  function failure(e: unknown) {
    errorCode.value = e instanceof ApiError ? e.code : ''
    if (accepted.value) error.value = 'accepted'
    else if (e instanceof ApiError && e.status === 409) { conflict.value = true; error.value = 'conflict' }
    else error.value = e instanceof ApiError && e.status === 422 ? 'rejected' : 'failed'
  }
  async function readConfig() { return checkConfig(await api.get<Config>(endpoint, { signal: controller.signal })) }
  function invalidateConfigRead() { configRead++; loading.value = false }
  async function load() {
    if (loading.value || busy.value) return
    const g = sequence, read = ++configRead; loading.value = true; error.value = ''
    const publishable = () => current(g) && read === configRead
    try { const next = await readConfig(); if (publishable()) config.value = next }
    catch (e) { if (publishable()) failure(e) }
    finally { if (publishable()) loading.value = false }
  }
  async function loadOptions() {
    if (optionsLoading.value) return
    const g = sequence; optionsLoading.value = true; optionsError.value = ''
    try { const next = checkOptions(await api.get<Options>(`${endpoint}/options`, { signal: controller.signal })); if (current(g)) options.value = next }
    catch { if (current(g)) optionsError.value = 'failed' }
    finally { if (current(g)) optionsLoading.value = false }
  }
  async function loadEffects() {
    if (effectsLoading.value) return
    const g = sequence; effectsLoading.value = true; effectsError.value = ''
    try { const next = checkEffects(await api.get<Effects>(`${endpoint}/effects`, { signal: controller.signal })); if (current(g)) effects.value = next }
    catch { if (current(g)) effectsError.value = 'failed' }
    finally { if (current(g)) effectsLoading.value = false }
  }
  function edit(value?: Binding) {
    if (!config.value || accepted.value || busy.value) return
    draft.value = value ? copy(value) : emptyBinding(); baseline.value = value ? copy(value) : null; draftVersion.value = config.value.version
    preview.value = null; compareCopy.value = null; conflict.value = false; error.value = ''; errorCode.value = ''; notice.value = ''
  }
  function close() { draft.value = null; baseline.value = null; compareCopy.value = null; preview.value = null; conflict.value = false; error.value = '' }
  async function previewDraft() {
    if (!draft.value || busy.value || accepted.value || conflict.value) return
    const g = sequence, key = draftKey.value; busy.value = true; error.value = ''; errorCode.value = ''
    // Inventory and dynamic references can change without a binding version bump.
    // Only this latest attempt may provide current preview evidence.
    preview.value = null; previewKey = ''
    try {
      const next = checkEffects(await api.post<Effects>(`${endpoint}/preview`, { binding: copy(draft.value), config_version: draftVersion.value }, { signal: controller.signal }))
      if (current(g) && key === draftKey.value) { preview.value = next; previewKey = key }
    } catch (e) { if (current(g)) failure(e) } finally { if (current(g)) busy.value = false }
  }
  async function confirmRead(g: number) {
    invalidateConfigRead()
    const next = await readConfig()
    if (!current(g)) return
    config.value = next
    if (!pendingVersion || next.version !== pendingVersion) { compareCopy.value = next; error.value = 'reviewAccepted'; return }
    if (pendingDelete ? next.bindings.some(b => b.id === pendingId) : !next.bindings.some(b => b.id === pendingId)) { error.value = 'reviewAccepted'; return }
    accepted.value = false
    if (pendingInput === draftKey.value || pendingDelete) close()
    notice.value = 'saved'; void loadEffects()
  }
  async function save(remove = false) {
    if (!draft.value || busy.value || accepted.value || conflict.value) return
    const binding = copy(draft.value), g = sequence, key = draftKey.value
    invalidateConfigRead()
    busy.value = true; error.value = ''; errorCode.value = ''; notice.value = ''
    try {
      const result: { version: string; binding?: Binding } = remove
        ? await api.delete<{ version: string }>(`${endpoint}/${encodeURIComponent(binding.id)}`, { body: { config_version: draftVersion.value, expected_revision: binding.revision }, signal: controller.signal })
        : binding.id
          ? await api.put<{ version: string; binding: Binding }>(`${endpoint}/${encodeURIComponent(binding.id)}`, { binding, config_version: draftVersion.value, expected_revision: binding.revision }, { signal: controller.signal })
          : await api.post<{ version: string; binding: Binding }>(endpoint, { binding, config_version: draftVersion.value }, { signal: controller.signal })
      if (!current(g)) return
      accepted.value = true; pendingInput = key; pendingDelete = remove; pendingVersion = ''; pendingId = binding.id
      if (!result || typeof result.version !== 'string' || !result.version) throw new Error('invalid_response')
      pendingVersion = result.version
      if (!remove) {
        if (!result.binding) throw new Error('invalid_response')
        pendingId = checkBinding(result.binding).id
      }
      await confirmRead(g)
    } catch (e) {
      if (current(g)) {
        if (!accepted.value && classifyMutationFailure(e) === 'unknown') { accepted.value = true; pendingInput = key; pendingDelete = remove; pendingVersion = ''; pendingId = binding.id }
        failure(e)
      }
    } finally { if (current(g)) busy.value = false }
  }
  async function confirmSave() {
    if (!accepted.value || busy.value) return
    const g = sequence; busy.value = true; error.value = ''
    try { await confirmRead(g) } catch (e) { if (current(g)) failure(e) } finally { if (current(g)) busy.value = false }
  }
  async function compareServer() {
    if (busy.value || !draft.value) return
    const g = sequence; busy.value = true; error.value = ''
    try { const next = await readConfig(); if (current(g)) compareCopy.value = next }
    catch (e) { if (current(g)) failure(e) } finally { if (current(g)) busy.value = false }
  }
  function rebase(choice: 'local' | 'server') {
    if (!compareCopy.value || !draft.value || accepted.value || busy.value) return
    const latest = compareCopy.value.bindings.find(b => b.id === draft.value!.id)
    if (draft.value.id && !latest && choice === 'local') { error.value = 'removed'; return }
    invalidateConfigRead()
    config.value = copy(compareCopy.value); draftVersion.value = config.value.version
    if (choice === 'server') { if (latest) { draft.value = copy(latest); baseline.value = copy(latest) } else close() }
    else if (latest) { draft.value = { ...draft.value, revision: latest.revision }; baseline.value = copy(latest) }
    conflict.value = false; compareCopy.value = null; preview.value = null; error.value = ''; notice.value = 'rebased'
  }
  // Explicit reconciliation after an unverified/moved accepted response. No automatic resubmit.
  function adoptServer() {
    if (!compareCopy.value || !accepted.value || busy.value) return
    invalidateConfigRead()
    config.value = copy(compareCopy.value); accepted.value = false; close(); notice.value = 'reconciled'; void loadEffects()
  }
  function clear() {
    sequence++; invalidateConfigRead(); controller.abort(); controller = new AbortController(); config.value = null; options.value = null; effects.value = null
    accepted.value = false; close(); loading.value = false; optionsLoading.value = false; effectsLoading.value = false; busy.value = false; optionsError.value = ''; effectsError.value = ''; notice.value = ''; errorCode.value = ''
  }
  return { config, options, effects, preview, loading, optionsLoading, effectsLoading, busy, error, errorCode, optionsError, effectsError, notice, draft, baseline, draftVersion, compareCopy, conflict, accepted, dirty, previewStale, effectsStale, optionsVerified, load, loadOptions, loadEffects, edit, close, previewDraft, save, confirmSave, compareServer, rebase, adoptServer, clear }
}
