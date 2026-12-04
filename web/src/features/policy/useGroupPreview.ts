import { onUnmounted, ref } from 'vue'
import { api, ApiError } from '../../api/client'
import { uiText } from '../../locales/redesign'
import type {
  GroupDraftPreviewPayload,
  GroupDraftPreviewResponse,
  ResolverDiagnostic,
} from './policyTypes'
import { DEFAULT_URLTEST_INTERVAL, DEFAULT_URLTEST_TOLERANCE } from './policyTypes'

export function sanitizeErrorMessage(msg: string): string {
  if (!msg) return ''
  return msg
    .replace(/(?:token|secret|password|key|auth|bearer|credential)[=:\s]+[A-Za-z0-9_\-\.]{8,}/gi, (match) => {
      const prefix = match.split(/[=:\s]+/)[0]
      return `${prefix}: [REDACTED]`
    })
    .replace(/[A-Za-z0-9_\-]{32,}/g, '[REDACTED]')
}

export function useGroupPreview() {
  const previewLoading = ref(false)
  const snapshotPreview = ref<GroupDraftPreviewResponse | null>(null)
  const previewDiagnostics = ref<Array<ResolverDiagnostic | string>>([])
  const previewError = ref('')
  const previewGeneration = ref(0)

  let previewDebounceTimer: ReturnType<typeof setTimeout> | null = null

  function clearTimer() {
    if (previewDebounceTimer) {
      clearTimeout(previewDebounceTimer)
      previewDebounceTimer = null
    }
  }

  async function executePreviewRequest(
    payload: GroupDraftPreviewPayload,
    gen: number
  ): Promise<void> {
    previewLoading.value = true
    previewError.value = ''

    try {
      const body: Record<string, unknown> = {
        group_id: payload.group_id,
        expected_revision: payload.expected_revision,
        name: payload.name,
        group_type: payload.group_type,
        sources: (payload.sources || []).map((s, idx) => ({
          ...s,
          position: s.position !== undefined ? s.position : idx,
        })),
        target: payload.target || 'mihomo',
      }
      if (payload.group_type === 'urltest') {
        body.urltest_interval = payload.urltest_interval ?? DEFAULT_URLTEST_INTERVAL
        body.urltest_tolerance = payload.urltest_tolerance ?? DEFAULT_URLTEST_TOLERANCE
      }
      if (payload.inherit_global_filter !== undefined) {
        body.inherit_global_filter = payload.inherit_global_filter
      }

      const res = await api.post<GroupDraftPreviewResponse>('/api/v1/policies/groups/preview', body)

      // Out of order response guard: if generation has advanced, discard response
      if (gen !== previewGeneration.value) {
        return
      }

      snapshotPreview.value = res
      previewDiagnostics.value = res.diagnostics || []
      previewError.value = ''
    } catch (err: any) {
      if (gen !== previewGeneration.value) {
        return
      }
      snapshotPreview.value = null
      if (err instanceof ApiError) {
        if (err.status === 422 && err.code === 'cycle_detected') {
          const cycle = (err.details as any)?.cycle_path || []
          previewError.value = uiText('子组引用形成循环：', 'Circular group reference: ') + cycle.join(' → ')
        } else {
          const raw = err.message || `HTTP ${err.status}`
          previewError.value = uiText('成员预览失败: ', 'Member preview failed: ') + sanitizeErrorMessage(raw)
        }
      } else {
        const raw = err instanceof Error ? err.message : uiText('未知错误', 'Unknown error')
        previewError.value = uiText('成员预览失败: ', 'Member preview failed: ') + sanitizeErrorMessage(raw)
      }
    } finally {
      if (gen === previewGeneration.value) {
        previewLoading.value = false
      }
    }
  }

  function schedulePreview(payload: GroupDraftPreviewPayload, delayMs = 250) {
    clearTimer()
    const gen = ++previewGeneration.value
    // The visible counts belong to the previous input, not the draft now being computed.
    snapshotPreview.value = null
    previewDiagnostics.value = []
    previewLoading.value = true

    previewDebounceTimer = setTimeout(() => {
      previewDebounceTimer = null
      void executePreviewRequest(payload, gen)
    }, delayMs)
  }

  function triggerImmediate(payload: GroupDraftPreviewPayload) {
    clearTimer()
    const gen = ++previewGeneration.value
    snapshotPreview.value = null
    previewDiagnostics.value = []
    void executePreviewRequest(payload, gen)
  }

  function invalidatePreview() {
    clearTimer()
    previewGeneration.value++
    snapshotPreview.value = null
    previewDiagnostics.value = []
    previewLoading.value = false
    previewError.value = ''
  }

  function cleanup() {
    clearTimer()
    previewGeneration.value++
    snapshotPreview.value = null
    previewDiagnostics.value = []
    previewLoading.value = false
    previewError.value = ''
  }

  onUnmounted(() => {
    cleanup()
  })

  return {
    previewLoading,
    snapshotPreview,
    previewDiagnostics,
    previewError,
    previewGeneration,
    schedulePreview,
    triggerImmediate,
    invalidatePreview,
    cleanup,
  }
}

export type UseGroupPreviewReturn = ReturnType<typeof useGroupPreview>
