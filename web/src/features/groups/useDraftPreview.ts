import { computed, onScopeDispose, ref, watch } from 'vue'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'
import { type GroupDraft, type GroupPreview, groupPreviewBody, validGroup } from './groupModel'
export function groupError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 409) return 'conflict'
    if (error.code === 'cycle_detected') return 'cycle'
    if (error.status === 422 || error.status === 400) return 'validation'
  }
  return 'failed'
}
/** Each result is owned by one exact draft, target, group and session epoch. */
export function useDraftPreview(getDraft: () => GroupDraft | null, getIdentity: () => { id: string; revision: number }, getTarget: () => string) {
  const { api, session } = useServices()
  const result = ref<GroupPreview | null>(null)
  const pending = ref(false)
  const error = ref('')
  let sequence = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let abort: AbortController | undefined
  const signature = computed(() => JSON.stringify([getDraft(), getIdentity(), getTarget(), session.epoch.value]))
  function invalidate() { sequence++; clearTimeout(timer); abort?.abort(); result.value = null; error.value = ''; pending.value = false }
  async function run() {
    invalidate()
    const draft = getDraft()
    if (!session.canRead.value || !draft || !validGroup(draft)) return
    const current = sequence
    abort = new AbortController()
    pending.value = true
    try {
      const body = groupPreviewBody(draft, getIdentity(), getTarget())
      const response = await api.post<GroupPreview>('/api/v1/policies/groups/preview', body, { signal: abort.signal })
      if (current !== sequence) return
      if (!response || !Array.isArray(response.members) || (response.diagnostics !== null && !Array.isArray(response.diagnostics)) || ![response.member_count, response.node_count, response.candidate_count, response.excluded_count].every(n => Number.isInteger(n) && n >= 0)) throw new Error('Invalid preview')
      // Go's empty diagnostics slice is legitimately encoded as null.
      result.value = { ...response, diagnostics: response.diagnostics ?? [] }
    } catch (err) { if (current === sequence) error.value = groupError(err) }
    finally { if (current === sequence) pending.value = false }
  }
  watch(signature, () => { invalidate(); if (getDraft() && validGroup(getDraft()!)) timer = setTimeout(() => void run(), 300) }, { immediate: true, flush: 'sync' })
  const unregister = session.registerCleanup(invalidate)
  onScopeDispose(() => { unregister(); invalidate() })
  return { result, pending, error, run, invalidate }
}
