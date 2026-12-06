import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useServices } from '../../shared/services'
import { ApiError } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'
import { directURL, downloadText, publicationPath, readBase, readMode, readPreview, readPublication, targets, validateBase, type Diagnostic, type Preview, type Publication, type Target } from './model'

export function useExports() {
  const { api, session } = useServices()
  const target = ref<Target>('mihomo')
  const secret = ref('')
  const preview = shallowRef<Preview>()
  const publication = shallowRef<Publication>()
  // A draft read is an observation, not proof that its earlier activation cannot arrive.
  const retainedAttempts = shallowRef<{ publication: Publication; preview: Preview }[]>([])
  const capability = ref('')
  const previewBusy = ref(false)
  const mutation = ref<'idle' | 'draft' | 'publishing' | 'revoking' | 'confirming' | 'unconfirmed'>('idle')
  const actionFailure = ref<'request' | 'conflict' | 'unconfirmed' | 'draftObserved' | null>(null)
  const diagnostics = shallowRef<Diagnostic[]>([])
  const requestId = ref<string>()
  const manualCopy = ref('')
  const copied = ref(false)
  const downloading = ref(false)
  const mode = useQuery({ queryKey: ['exports', 'mode', session.epoch], enabled: session.canRead, queryFn: async ({ signal }) => readMode(await api.get('/api/v1/settings/auth', { signal })) })
  const base = useQuery({ queryKey: ['exports', 'base', session.epoch], enabled: session.canRead, queryFn: async ({ signal }) => readBase(await api.get('/api/v1/settings/public-base-url', { signal })) })
  // A stale previously known mode/base is not permission to send a new credential-bearing link.
  // Bind URLs to the live session, not only the query cache (cleanup order must not grant delivery).
  const deliveryReady = computed(() => session.canRead.value && mode.data.value !== undefined && base.data.value !== undefined && !mode.error.value && !base.error.value && !mode.isFetching.value && !base.isFetching.value)
  const liveURL = computed(() => deliveryReady.value ? directURL(target.value, base.data.value!, mode.data.value!, secret.value, window.location.origin) : '')
  const frozenURL = computed(() => deliveryReady.value && publication.value?.state === 'active' && mutation.value === 'idle' && capability.value ? validateBase(base.data.value || window.location.origin) + capability.value : '')
  const busy = computed(() => previewBusy.value || ['publishing', 'revoking', 'confirming'].includes(mutation.value))
  const canPublish = computed(() => !!preview.value && !busy.value && mutation.value === 'idle' && !publication.value && !retainedAttempts.value.some(item => item.publication.id === preview.value?.snapshot_id))
  let sequence = 0
  let deliveryVersion = 0
  let clipboardRequest = 0
  let controller: AbortController | undefined
  let expectedState: Publication['state'] = 'active'
  let readback: { id: string; digest: string; contentDigest: string } | undefined
  function start() {
    requestId.value = undefined
    controller?.abort(); controller = new AbortController()
    const id = ++sequence; const epoch = session.epoch.value; const selected = target.value
    return { signal: controller.signal, selected, current: () => id === sequence && epoch === session.epoch.value && selected === target.value && !controller?.signal.aborted }
  }
  function clear() {
    sequence++; controller?.abort(); secret.value = ''; preview.value = undefined; publication.value = undefined; retainedAttempts.value = []; capability.value = ''
    previewBusy.value = false; mutation.value = 'idle'; readback = undefined; requestId.value = undefined; actionFailure.value = null; diagnostics.value = []; manualCopy.value = ''; copied.value = false; downloading.value = false
  }
  const unregister = session.registerCleanup(clear)
  onScopeDispose(() => { unregister(); clear() })
  watch(target, clear, { flush: 'sync' })
  // Delivery settings and exact URLs share a synchronous invalidation boundary.
  // Retained query data is not permission to keep showing/copying a link during a failed refresh.
  watch([deliveryReady, mode.data, base.data, liveURL, frozenURL], () => {
    deliveryVersion++; clipboardRequest++; manualCopy.value = ''; copied.value = false
  }, { flush: 'sync' })
  function failure(error: unknown) {
    requestId.value = error instanceof ApiError ? error.requestId : undefined
    diagnostics.value = error instanceof ApiError ? error.details?.diagnostics ?? [] : []
    actionFailure.value = error instanceof ApiError && error.status === 409 ? 'conflict' : 'request'
  }
  async function refreshPreview() {
    if (busy.value || mutation.value !== 'idle') return
    const operation = start()
    previewBusy.value = true; actionFailure.value = null; diagnostics.value = []
    try {
      const result = readPreview(await api.post('/api/v1/publications/preview', { target: operation.selected }, { signal: operation.signal }), operation.selected)
      if (retainedAttempts.value.some(item => item.publication.id === result.snapshot_id)) throw new ApiError(200, 'invalid_response')
      if (operation.current()) { preview.value = result; diagnostics.value = result.diagnostics }
    } catch (error) { if (operation.current()) failure(error) }
    finally { if (operation.current()) previewBusy.value = false }
  }
  async function confirmPublication(operation: ReturnType<typeof start>) {
    if (!readback) return
    const pending = readback
    mutation.value = 'confirming'
    try {
      const canonical = readPublication(await api.get(`/api/v1/publications/${encodeURIComponent(pending.id)}`, { signal: operation.signal }), operation.selected)
      if (canonical.id !== pending.id || canonical.snapshot_digest !== pending.digest || canonical.content_digest !== pending.contentDigest) throw new ApiError(200, 'invalid_response')
      if (!operation.current()) return
      publication.value = canonical
      if (canonical.state === 'draft') {
        mutation.value = 'draft'; actionFailure.value = 'draftObserved'; capability.value = ''
      } else if (canonical.state === expectedState || canonical.state === 'revoked') {
        mutation.value = 'idle'; actionFailure.value = null
      } else {
        // E.g. an unknown revoke is still observed active: keep its link quarantined.
        mutation.value = 'unconfirmed'; actionFailure.value = 'unconfirmed'
      }
      if (canonical.state === 'revoked') { capability.value = ''; manualCopy.value = '' }
    } catch (error) { if (operation.current()) { requestId.value = error instanceof ApiError ? error.requestId : undefined; mutation.value = 'unconfirmed'; actionFailure.value = 'unconfirmed' } }
  }
  async function publish() {
    if (!canPublish.value || !preview.value) return
    const snapshot = preview.value
    const operation = start()
    mutation.value = 'publishing'; actionFailure.value = null
    readback = { id: snapshot.snapshot_id, digest: snapshot.snapshot_digest, contentDigest: snapshot.content_digest }; expectedState = 'active'
    let accepted = false
    try {
      const result = await api.post('/api/v1/publications', { target: operation.selected, snapshot_id: snapshot.snapshot_id }, { signal: operation.signal })
      accepted = true
      const next = readPublication(result, operation.selected)
      if (next.id !== snapshot.snapshot_id || next.snapshot_digest !== snapshot.snapshot_digest || next.content_digest !== snapshot.content_digest || next.state !== 'active') throw new ApiError(200, 'invalid_response')
      if (!operation.current()) return
      publication.value = next; expectedState = 'active'
      try { capability.value = publicationPath(result, next.id) } catch { capability.value = '' }
      await confirmPublication(operation)
    } catch (error) {
      if (!operation.current()) return
      if (accepted || classifyMutationFailure(error) === 'unknown') {
        await confirmPublication(operation)
      } else { mutation.value = 'idle'; readback = undefined; failure(error) }
    }
  }
  async function retryConfirmation() { if (!busy.value && readback && ['unconfirmed', 'draft'].includes(mutation.value)) await confirmPublication(start()) }
  async function regenerateDraft() {
    if (mutation.value !== 'draft' || !preview.value || !publication.value || busy.value) return
    const previous = { publication: publication.value, preview: preview.value }
    const operation = start(); previewBusy.value = true
    try {
      const next = readPreview(await api.post('/api/v1/publications/preview', { target: operation.selected }, { signal: operation.signal }), operation.selected)
      // A new workspace must never reactivate any unresolved attempt's original ID.
      if (next.snapshot_id === previous.publication.id || retainedAttempts.value.some(item => item.publication.id === next.snapshot_id)) throw new ApiError(200, 'invalid_response')
      if (!operation.current()) return
      retainedAttempts.value = [...retainedAttempts.value, previous]
      publication.value = undefined; capability.value = ''; readback = undefined
      preview.value = next; diagnostics.value = next.diagnostics; mutation.value = 'idle'; actionFailure.value = null
    } catch (error) { if (operation.current()) failure(error) }
    finally { if (operation.current()) previewBusy.value = false }
  }
  async function inspectRetained(id: string) {
    if (busy.value || mutation.value !== 'idle' || publication.value) return
    const previous = retainedAttempts.value.find(item => item.publication.id === id)
    if (!previous) return
    retainedAttempts.value = retainedAttempts.value.filter(item => item !== previous)
    preview.value = previous.preview; publication.value = previous.publication; capability.value = ''
    readback = { id, digest: previous.preview.snapshot_digest, contentDigest: previous.preview.content_digest }; expectedState = 'active'
    await confirmPublication(start())
  }
  async function revoke() {
    if (!publication.value || publication.value.state !== 'active' || busy.value || mutation.value !== 'idle') return
    const operation = start()
    mutation.value = 'revoking'; actionFailure.value = null; expectedState = 'revoked'
    readback = { id: publication.value.id, digest: publication.value.snapshot_digest, contentDigest: publication.value.content_digest }
    manualCopy.value = ''; copied.value = false
    try {
      await api.post(`/api/v1/publications/${encodeURIComponent(publication.value.id)}/revoke`, undefined, { signal: operation.signal })
      if (operation.current()) await confirmPublication(operation)
    } catch (error) {
      if (!operation.current()) return
      // A lost response may have revoked the capability. Read first, never repeat the write.
      if (classifyMutationFailure(error) === 'unknown' || error instanceof ApiError && error.status === 409) await confirmPublication(operation)
      else { mutation.value = 'idle'; expectedState = 'active'; failure(error) }
    }
  }
  async function copy(text: string) {
    if (!text || !deliveryReady.value || (text !== liveURL.value && text !== frozenURL.value)) return
    const epoch = session.epoch.value; const version = sequence; const delivery = deliveryVersion; const request = ++clipboardRequest
    copied.value = false; manualCopy.value = ''
    const current = () => epoch === session.epoch.value && version === sequence && delivery === deliveryVersion && request === clipboardRequest && deliveryReady.value && (text === liveURL.value || text === frozenURL.value)
    try { await navigator.clipboard.writeText(text); if (current()) copied.value = true }
    catch { if (current()) manualCopy.value = text }
  }
  async function download(kind: 'live' | 'frozen') {
    const path = kind === 'live' ? liveURL.value : frozenURL.value
    if (!path || downloading.value) return
    const epoch = session.epoch.value; const selected = target.value; const version = sequence; const delivery = deliveryVersion
    const current = () => epoch === session.epoch.value && selected === target.value && version === sequence && delivery === deliveryVersion && deliveryReady.value
    downloading.value = true; actionFailure.value = null
    try {
      const response = await fetch(path, { credentials: 'omit', redirect: 'error', cache: 'no-store', referrerPolicy: 'no-referrer' })
      if (!response.ok) throw new Error('Export unavailable')
      const blob = await response.blob()
      if (current()) downloadText(blob, targets.find(t => t.id === selected)!.filename)
    } catch { if (current()) actionFailure.value = 'request' }
    finally { if (epoch === session.epoch.value && selected === target.value) downloading.value = false }
  }
  function newSnapshot() { if (publication.value?.state === 'revoked' && mutation.value === 'idle') { publication.value = undefined; preview.value = undefined; readback = undefined; capability.value = ''; diagnostics.value = [] } }
  function downloadPreview() { if (preview.value) downloadText(preview.value.content, targets.find(t => t.id === preview.value!.target)!.filename, preview.value.content_type) }
  return { target, secret, preview, publication, retainedAttempts, previewBusy, mutation, actionFailure, requestId, diagnostics, manualCopy, copied, downloading, mode, base, deliveryReady, liveURL, frozenURL, busy, canPublish, refreshPreview, publish, retryConfirmation, regenerateDraft, inspectRetained, revoke, copy, download, downloadPreview, newSnapshot }
}
