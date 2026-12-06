import { computed, onScopeDispose, ref } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { groupError } from './useDraftPreview'
import { ApiError } from '../../shared/api/transport'
import { mutationFailure, receiptID } from './mutationReceipt'
import { allGroups, assertGroup, assertPage, blankGroup, groupBody, groupDraft, validGroup, type Group, type Page } from './groupModel'
const base = '/api/v1/policies/groups'
/** Editing is isolated from query facts; reads never automatically reset a draft. */
export function useGroupDesk() {
  const { api, session, queryClient } = useServices()
  const search = ref('')
  const page = ref(1)
  const pageSize = 20
  const list = useQuery({ queryKey: computed(() => ['groups', 'list', session.epoch.value, search.value, page.value]), enabled: session.canRead,
    queryFn: async ({ signal }) => assertPage(await api.get<Page<Group>>(base, { signal, params: { search: search.value, page: page.value, page_size: pageSize } })) })
  const open = ref(false)
  const loading = ref(false)
  const loaded = ref(false)
  const busy = ref(false)
  const identity = ref({ id: '', revision: 0 })
  const draft = ref(blankGroup())
  const baseline = ref(JSON.stringify(draft.value))
  const outcome = ref<'idle' | 'accepted' | 'unknown'>('idle')
  const accepted = computed(() => outcome.value === 'accepted')
  const pending = computed(() => outcome.value !== 'idle')
  const manualRequired = ref(false)
  const readReady = ref(false)
  const verification = ref<Group[] | null>(null)
  const dirty = computed(() => pending.value || (open.value && baseline.value !== JSON.stringify(draft.value)))
  const error = ref('')
  const confirmed = ref(false)
  let generation = 0
  let pendingRead: (() => Promise<void>) | undefined
  let abort: AbortController | undefined
  function reset() {
    generation++; abort?.abort(); pendingRead = undefined; open.value = false; loading.value = false; loaded.value = false; busy.value = false; outcome.value = 'idle'; confirmed.value = false
    manualRequired.value = false; readReady.value = false; verification.value = null
    identity.value = { id: '', revision: 0 }; draft.value = blankGroup(); baseline.value = JSON.stringify(draft.value); error.value = ''
  }
  function load(group: Group) { identity.value = { id: group.id, revision: group.revision }; draft.value = groupDraft(group); baseline.value = JSON.stringify(draft.value) }
  async function edit(id?: string) {
    if (busy.value || pending.value) return
    reset(); open.value = true; identity.value = { id: id ?? '', revision: 0 }
    if (!id) { loaded.value = true; return }
    const current = generation
    abort = new AbortController(); loading.value = true
    try { const group = assertGroup(await api.get<Group>(`${base}/${encodeURIComponent(id)}`, { signal: abort.signal })); if (current === generation) { load(group); loaded.value = true } }
    catch { if (current === generation) error.value = 'readFailed' }
    finally { if (current === generation) loading.value = false }
  }
  async function refreshList() {
    await queryClient.invalidateQueries({ queryKey: ['groups'] })
    const result = await list.refetch()
    if (result.isError) throw result.error
  }
  async function reconcile() {
    if (!pendingRead || busy.value) return
    busy.value = true; error.value = ''; readReady.value = false
    const current = generation
    try {
      await pendingRead()
      if (current !== generation) return
      readReady.value = true
      if (manualRequired.value) error.value = outcome.value === 'unknown' ? 'unknown' : 'manual'
      else { outcome.value = 'idle'; confirmed.value = true; pendingRead = undefined }
    } catch { if (current === generation) error.value = outcome.value === 'unknown' ? 'unknown' : 'accepted' }
    finally { if (current === generation) busy.value = false }
  }
  function finishReconciliation() {
    if (busy.value || !pending.value || !manualRequired.value || !readReady.value) return
    // Explicit review closes this operation, never turns its original draft into
    // another create or claims that a transport-unknown command succeeded.
    reset(); error.value = 'reviewed'
  }
  async function save() {
    if (busy.value || !loaded.value || loading.value || pending.value || !validGroup(draft.value)) return
    busy.value = true; error.value = ''; confirmed.value = false; readReady.value = false; verification.value = null
    const current = generation
    const id = identity.value.id
    const body = groupBody(draft.value)
    let savedID = id
    try {
      const response = id ? await api.patch<Group>(`${base}/${encodeURIComponent(id)}`, { ...body, expected_revision: identity.value.revision }) : await api.post<Group>(base, body)
      if (current !== generation) return
      outcome.value = 'accepted'
      savedID = id || receiptID(response) || ''
    } catch (err) {
      if (current !== generation) return
      const failure = mutationFailure(err)
      if (failure === 'rejected') error.value = groupError(err)
      else outcome.value = failure
    } finally { if (current === generation) busy.value = false }
    if (current !== generation || !pending.value) return
    manualRequired.value = outcome.value === 'unknown' || !savedID
    pendingRead = async () => {
      // Never guess a created identity from a name match.
      const records = savedID ? [assertGroup(await api.get<Group>(`${base}/${encodeURIComponent(savedID)}`))] : await allGroups(api)
      await refreshList()
      if (current !== generation) return
      verification.value = records
      if (!manualRequired.value && records[0]) load(records[0])
    }
    await reconcile()
  }
  async function remove(group: Group) {
    if (busy.value || pending.value) return
    busy.value = true; error.value = ''; confirmed.value = false; readReady.value = false; verification.value = null
    const current = generation
    try {
      await api.delete(`${base}/${encodeURIComponent(group.id)}`)
      if (current !== generation) return
      outcome.value = 'accepted'
    } catch (err) {
      if (current !== generation) return
      const failure = mutationFailure(err)
      if (failure === 'rejected') error.value = groupError(err)
      else outcome.value = failure
    } finally { if (current === generation) busy.value = false }
    if (current !== generation || !pending.value) return
    manualRequired.value = outcome.value === 'unknown'
    pendingRead = async () => {
      let records: Group[] = []
      try { records = [assertGroup(await api.get<Group>(`${base}/${encodeURIComponent(group.id)}`))] }
      catch (err) { if (!(err instanceof ApiError && err.status === 404)) throw err }
      await refreshList()
      if (current !== generation) return
      verification.value = records
      if (!manualRequired.value && records.length) throw new Error('Deleted group is still present')
      if (!manualRequired.value && identity.value.id === group.id) { open.value = false; baseline.value = JSON.stringify(draft.value) }
    }
    await reconcile()
  }
  const unregister = session.registerCleanup(reset)
  onScopeDispose(() => { unregister(); reset() })
  return { search, page, pageSize, list, open, loading, loaded, busy, identity, draft, dirty, error, accepted, pending, manualRequired, readReady, verification, confirmed, edit, reset, save, remove, reconcile, finishReconciliation }
}
