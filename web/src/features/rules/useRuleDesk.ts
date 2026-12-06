import { computed, onScopeDispose, ref } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'
import { readRules, type RulesSnapshot, type RuleValidationResult } from './ruleModel'
import { mutationFailure, receiptID } from '../groups/mutationReceipt'
interface WriteOptions {
  afterRead?: () => void
  receive?: (response: unknown) => boolean
  verify?: (snapshot: RulesSnapshot) => boolean
}
interface BackfillReceipt { status: 'backfilled'; count: number }
const base = '/api/v1/policies'
export function useRuleDesk() {
  const { api, session, queryClient } = useServices()
  const snapshot = useQuery({ queryKey: computed(() => ['rules', 'workspace', session.epoch.value]), enabled: session.canRead, queryFn: ({ signal }) => readRules(api, signal) })
  const busy = ref(false)
  const outcome = ref<'idle' | 'accepted' | 'unknown'>('idle')
  const accepted = computed(() => outcome.value === 'accepted')
  const pending = computed(() => outcome.value !== 'idle')
  const manualRequired = ref(false)
  const readReady = ref(false)
  const verification = ref<RulesSnapshot | null>(null)
  const backfillRequested = ref(false)
  const backfillReceipt = ref<BackfillReceipt | null>(null)
  const confirmed = ref(false)
  const error = ref('')
  const validation = ref<RuleValidationResult | null>(null)
  const validating = ref(false)
  let generation = 0
  let validationSequence = 0
  let operation: WriteOptions | undefined
  async function reconcile() {
    if (busy.value || !pending.value) return
    const current = generation
    busy.value = true; error.value = ''; readReady.value = false
    try {
      const result = await snapshot.refetch()
      if (current !== generation) return
      if (result.isError || !result.data) throw result.error
      verification.value = result.data
      if (!manualRequired.value && operation?.verify && !operation.verify(result.data)) throw new Error('Saved result not present in canonical data')
      readReady.value = true
      if (manualRequired.value) error.value = outcome.value === 'unknown' ? 'unknown' : 'manual'
      else {
        outcome.value = 'idle'; confirmed.value = true
        operation?.afterRead?.(); operation = undefined
      }
    } catch { if (current === generation) error.value = outcome.value === 'unknown' ? 'unknown' : 'accepted' }
    finally { if (current === generation) busy.value = false }
  }
  function finishReconciliation() {
    if (busy.value || !pending.value || !manualRequired.value || !readReady.value) return
    outcome.value = 'idle'; confirmed.value = false; error.value = 'reviewed'
    // Close the consumed editor instead of enabling its original create again.
    operation?.afterRead?.(); operation = undefined
  }
  async function mutate(write: () => Promise<unknown>, options: WriteOptions = {}, isBackfill = false): Promise<boolean> {
    if (busy.value || pending.value || snapshot.isFetching.value || !snapshot.data.value) return false
    busy.value = true; error.value = ''; confirmed.value = false; validation.value = null; validationSequence++; validating.value = false
    manualRequired.value = false; readReady.value = false; verification.value = null
    backfillRequested.value = isBackfill; backfillReceipt.value = null
    const current = generation
    try {
      const response = await write()
      if (current !== generation) return false
      outcome.value = 'accepted'
      // Missing/malformed create IDs or operation receipts cannot justify replay.
      manualRequired.value = options.receive ? !options.receive(response) : false
    } catch (err) {
      if (current !== generation) return false
      const failure = mutationFailure(err)
      if (failure === 'rejected') error.value = err instanceof ApiError && err.status === 409 ? 'conflict' : err instanceof ApiError && [400, 422].includes(err.status) ? 'validation' : 'writeFailed'
      else {
        outcome.value = failure
        manualRequired.value = failure === 'unknown' || !!options.receive
      }
    } finally { if (current === generation) busy.value = false }
    if (current !== generation || !pending.value) return false
    operation = options
    await reconcile()
    return true
  }
  async function validate() {
    if (busy.value || pending.value || validating.value) return
    const sequence = ++validationSequence
    const current = generation
    validation.value = null; validating.value = true; error.value = ''
    try {
      const response = await api.post<RuleValidationResult>(`${base}/validate`)
      if (current !== generation || sequence !== validationSequence) return
      if (!response || typeof response.valid !== 'boolean' || (response.issues && !Array.isArray(response.issues))) throw new Error('Invalid validation')
      validation.value = response
    } catch { if (current === generation && sequence === validationSequence) error.value = 'validateFailed' }
    finally { if (current === generation && sequence === validationSequence) validating.value = false }
  }
  function createRecord(kind: 'rules' | 'categories', body: unknown, afterRead: () => void) {
    let id: string | undefined
    return mutate(() => api.post(`${base}/${kind}`, body), {
      afterRead, receive: response => !!(id = receiptID(response)),
      verify: data => data[kind].some(record => record.id === id),
    })
  }
  const createRule = (body: unknown, done: () => void) => createRecord('rules', body, done)
  const updateRule = (id: string, body: unknown, done?: () => void) => mutate(() => api.put(`${base}/rules/${encodeURIComponent(id)}`, body), { afterRead: done, verify: data => data.rules.some(rule => rule.id === id) })
  const deleteRule = (id: string) => mutate(() => api.delete(`${base}/rules/${encodeURIComponent(id)}`), { verify: data => !data.rules.some(rule => rule.id === id) })
  const createCategory = (body: unknown, done: () => void) => createRecord('categories', body, done)
  const updateCategory = (id: string, body: unknown, done: () => void) => mutate(() => api.put(`${base}/categories/${encodeURIComponent(id)}`, body), { afterRead: done, verify: data => data.categories.some(category => category.id === id) })
  const deleteCategory = (id: string) => mutate(() => api.delete(`${base}/categories/${encodeURIComponent(id)}`), { verify: data => !data.categories.some(category => category.id === id) })
  const reorderCategories = (order: string[]) => mutate(() => api.put(`${base}/categories/reorder`, { order }))
  const reorderRules = (category: string, order: string[]) => mutate(() => api.put(`${base}/rules/reorder`, { revision_id: snapshot.data.value?.revision, ...(category ? { category_id: category } : {}), order }))
  const backfill = () => mutate(() => api.post(`${base}/rules/backfill`, {}), { receive: response => {
    if (!response || typeof response !== 'object' || !('status' in response) || response.status !== 'backfilled' || !('count' in response) || typeof response.count !== 'number' || !Number.isSafeInteger(response.count) || response.count < 0) return false
    backfillReceipt.value = { status: 'backfilled', count: response.count }
    return true
  } }, true)
  function reset() {
    generation++; validationSequence++; busy.value = false; outcome.value = 'idle'; confirmed.value = false; error.value = ''; validation.value = null; validating.value = false; operation = undefined
    manualRequired.value = false; readReady.value = false; verification.value = null; backfillRequested.value = false; backfillReceipt.value = null
  }
  const unregister = session.registerCleanup(reset)
  onScopeDispose(() => { unregister(); reset(); void queryClient.cancelQueries({ queryKey: ['rules'] }) })
  return { snapshot, busy, accepted, pending, manualRequired, readReady, verification, backfillRequested, backfillReceipt, confirmed, error, validation, validating, reconcile, finishReconciliation, validate, createRule, updateRule, deleteRule, createCategory, updateCategory, deleteCategory, reorderCategories, reorderRules, backfill }
}
