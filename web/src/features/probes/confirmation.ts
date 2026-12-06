import { ref } from 'vue'
import { ApiError } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'

export type Confirmation = 'idle' | 'submitting' | 'accepted' | 'confirmed' | 'conflict' | 'rejected' | 'uncertain'
/** A mutation receipt is not a canonical read. An ambiguous POST must never become a fresh POST automatically. */
export function createConfirmation<T>() {
  const state = ref<Confirmation>('idle')
  const error = ref('')
  let generation = 0
  let accepted: T | undefined
  async function reconcile(read: (receipt: T) => Promise<void>) {
    if (accepted === undefined || state.value === 'submitting') return false
    const ticket = generation
    try { await read(accepted); if (ticket !== generation) return false; state.value = 'confirmed'; error.value = ''; return true }
    catch { if (ticket === generation) { state.value = 'accepted'; error.value = 'readback' }; return false }
  }
  async function submit(write: () => Promise<T>, read: (receipt: T) => Promise<void>) {
    if (!['idle', 'conflict', 'rejected'].includes(state.value)) return false
    const ticket = ++generation
    state.value = 'submitting'; error.value = ''
    try {
      const receipt = await write()
      if (ticket !== generation) return false
      accepted = receipt; state.value = 'accepted'
    } catch (cause) {
      if (ticket !== generation) return false
      const rejected = classifyMutationFailure(cause) === 'rejected'
      state.value = rejected ? cause instanceof ApiError && cause.status === 409 ? 'conflict' : 'rejected' : 'uncertain'
      error.value = state.value
      return false
    }
    return reconcile(read)
  }
  function reset() { generation++; accepted = undefined; state.value = 'idle'; error.value = '' }
  return { state, error, submit, reconcile, reset }
}
