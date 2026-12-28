import { onScopeDispose, ref, watch } from 'vue'
import { ApiError, errorText } from '@/api/client'
import { session } from '@/features/auth/session'
import { t } from '@/locale'
import type { Diagnostic } from './delivery'

// A delivery operation is exclusive. Session expiry invalidates even successful late replies.
export function useOperation(clear: () => void) {
  const busy = ref(false)
  const error = ref('')
  const findings = ref<Diagnostic[]>([])
  let controller: AbortController | undefined
  function invalidate() {
    controller?.abort()
    controller = undefined
    busy.value = false
    findings.value = []
    error.value = ''
    clear()
  }
  watch(() => session.generation, invalidate, { flush: 'sync' })
  watch(() => session.authenticated, ready => { if (!ready) invalidate() }, { flush: 'sync' })
  onScopeDispose(invalidate)
  async function run(work: (signal: AbortSignal) => Promise<void>) {
    if (busy.value) return
    const op = controller = new AbortController()
    error.value = ''
    findings.value = []
    busy.value = true
    try { await work(op.signal) }
    catch (cause) {
      if (op.signal.aborted) return
      const rejected = cause instanceof ApiError && cause.code === 'publication_preflight_rejected'
      error.value = rejected ? t('预检未通过，请先修复以下问题。', 'Preflight rejected. Resolve the findings first.') : errorText(cause)
      if (cause instanceof ApiError) {
        if (cause.code === 'clipboard_unavailable') {
          error.value = t('未复制。请检查剪贴板权限或使用 HTTPS 后重试。', 'Not copied. Check clipboard permissions or use HTTPS, then retry.')
        }
        const details = cause.details as {diagnostics?: Diagnostic[]} | undefined
        if (Array.isArray(details?.diagnostics)) findings.value = details.diagnostics.filter(d => typeof d?.code === 'string')
        if (!findings.value.length && cause.status === 422) findings.value = [{ code: cause.code }]
      }
    } finally {
      if (controller === op) busy.value = false
    }
  }
  return { busy, error, findings, run, invalidate }
}
