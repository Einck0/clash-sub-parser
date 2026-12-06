import { computed, onScopeDispose, shallowRef, toRaw } from 'vue'
import { useServices } from '../services'

/** Pass an empty form, not server data. Load confirmed data via reset explicitly. */
export function useDraft<T>(empty: T, clone: (value: T) => T = value => structuredClone(toRaw(value))) {
  const { session } = useServices()
  const baseline = shallowRef(clone(empty))
  const value = shallowRef(clone(empty))
  const dirty = computed(() => JSON.stringify(value.value) !== JSON.stringify(baseline.value))
  const update = (next: T) => { value.value = clone(next) }
  // Call only after a canonical GET, or explicit discard/reload; never from a query watch.
  const reset = (confirmed: T) => { baseline.value = clone(confirmed); value.value = clone(confirmed) }
  const clear = () => reset(empty)
  const unregister = session.registerCleanup(clear)
  onScopeDispose(() => { unregister(); clear() })
  return { value: computed(() => value.value), dirty, update, reset }
}
