import { computed, ref, type Ref } from 'vue'
import { ApiError } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
export interface SettingOptions<S, D> { empty: () => D; read: (signal: AbortSignal) => Promise<unknown>; check: (value: unknown) => S; project: (saved: S) => D; confirmEqual?: (acknowledged: S, readBack: S) => boolean; write: (draft: D, signal: AbortSignal) => Promise<unknown> }
/** Independent endpoint transaction. Accepted writes can only be followed by GET. */
export function createSetting<S, D>(options: SettingOptions<S, D>) {
  const saved = ref<S | null>(null) as Ref<S | null>, draft = ref<D>(options.empty()) as Ref<D>, baseline = ref<D>(options.empty()) as Ref<D>
  const busy = ref(false), error = ref(''), notice = ref(''), accepted = ref(false), serverCopy = ref<S | null>(null) as Ref<S | null>
  let generation = 0, controller = new AbortController(), acceptedDraft = '', acceptedExpected: S | null = null
  const dirty = computed(() => accepted.value || !!saved.value && JSON.stringify(draft.value) !== JSON.stringify(baseline.value))
  function apply(value: S) { saved.value = clone(value); draft.value = clone(options.project(value)); baseline.value = clone(draft.value); serverCopy.value = null; accepted.value = false; acceptedExpected = null }
  function failure(e: unknown) { error.value = accepted.value ? 'accepted' : e instanceof ApiError && e.status === 409 ? 'conflict' : e instanceof ApiError && [400, 422].includes(e.status) ? 'invalid' : 'failed' }
  async function run(work: (current: () => boolean) => Promise<void>) {
    if (busy.value) return
    const g = generation; busy.value = true; error.value = ''; notice.value = ''
    try { await work(() => g === generation) } catch (e) { if (g === generation) failure(e) } finally { if (g === generation) busy.value = false }
  }
  async function read() { return options.check(await options.read(controller.signal)) }
  async function load() { await run(async current => { const next = await read(); if (current()) apply(next) }) }
  async function confirmRead(current: () => boolean) {
    const next = await read()
    if (!current()) return
    if (acceptedExpected === null || !(options.confirmEqual ? options.confirmEqual(acceptedExpected, next) : JSON.stringify(options.project(next)) === JSON.stringify(options.project(acceptedExpected)))) { serverCopy.value = next; error.value = 'reviewAccepted'; return }
    if (JSON.stringify(draft.value) === acceptedDraft) apply(next)
    else { saved.value = clone(next); baseline.value = clone(options.project(next)); accepted.value = false; acceptedExpected = null }
    notice.value = 'saved'
  }
  async function save() {
    if (!saved.value || accepted.value) return
    await run(async current => {
      const captured = clone(draft.value), key = JSON.stringify(captured)
      let result: unknown
      try { result = await options.write(captured, controller.signal) }
      catch (e) {
        if (current() && classifyMutationFailure(e) === 'unknown') { accepted.value = true; acceptedDraft = key; acceptedExpected = null }
        throw e
      }
      if (!current()) return
      accepted.value = true; acceptedDraft = key; acceptedExpected = null
      acceptedExpected = options.check(result)
      await confirmRead(current)
    })
  }
  async function confirmSave() { if (accepted.value) await run(confirmRead) }
  function adoptServer() { if (serverCopy.value && !busy.value) { apply(serverCopy.value); notice.value = 'reconciled' } }
  function clear() {
    generation++; controller.abort(); controller = new AbortController(); saved.value = null; draft.value = options.empty(); baseline.value = options.empty(); busy.value = false; error.value = ''; notice.value = ''; accepted.value = false; serverCopy.value = null; acceptedExpected = null; acceptedDraft = ''
  }
  return { saved, draft, busy, error, notice, accepted, serverCopy, dirty, apply, load, save, confirmSave, adoptServer, clear }
}
