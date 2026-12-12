import { getCurrentScope, onScopeDispose, ref } from 'vue'
import { createLatestRequest } from '../../composables/latestRequest'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import type {
  ProxyChainBinding,
  ProxyChainConfig,
  OptionsResult,
  EffectsResult,
  ChainEffect,
  EffectNode,
} from './types'

export function useChains() {
  const syncedAt = ref({ bindings: '', options: '', effects: '' })
  const bindings = ref<ProxyChainBinding[]>([])
  const configVersion = ref<string>('')
  const loading = ref(false)
  const error = ref<string | null>(null)

  const options = ref<OptionsResult>({
    nodes: [],
    groups: [],
    subscriptions: [],
  })
  const optionsLoading = ref(false)
  const optionsLoaded = ref(false)
  const optionsError = ref<string | null>(null)

  const effects = ref<ChainEffect[]>([])
  const nodes = ref<EffectNode[]>([])
  const effectsLoading = ref(false)
  const effectsLoaded = ref(false)
  const effectsVersion = ref('')
  const effectsError = ref<string | null>(null)

  // Per-row busy & error tracking
  const rowBusy = ref<Record<string, boolean>>({})
  const rowError = ref<Record<string, string | null>>({})

  // Delete modal state
  const isDeleteModalOpen = ref(false)
  const bindingToDelete = ref<ProxyChainBinding | null>(null)
  const deleteLoading = ref(false)
  const deleteError = ref<string | null>(null)

  const bindingRead = createLatestRequest<boolean>()
  const optionRead = createLatestRequest<boolean>()
  const effectRead = createLatestRequest<boolean>()
  if (getCurrentScope()) onScopeDispose(() => {
    bindingRead.invalidate()
    optionRead.invalidate()
    effectRead.invalidate()
  })

  function acceptWrite() {
    // A list read begun before this acknowledged write cannot undo it.
    bindingRead.invalidate()
    effectRead.invalidate()
    loading.value = false
    effectsLoading.value = false
  }

  function loadBindings() {
    return bindingRead.run('bindings', async isCurrent => {
      loading.value = true
      try {
        const res = await api.get<ProxyChainConfig>('/api/v1/proxy-chains')
        if (!isCurrent()) return false
        error.value = null
        bindings.value = res.bindings || []
        configVersion.value = res.version || ''
        syncedAt.value.bindings = new Date().toISOString()
        return true
      } catch (err: any) {
        if (isCurrent()) error.value = displayText(err?.message || 'Failed to load proxy chain bindings')
        return false
      } finally {
        if (isCurrent()) loading.value = false
      }
    })
  }

  function loadOptions() {
    return optionRead.run('options', async isCurrent => {
      optionsLoading.value = true
      optionsError.value = null
      try {
        const res = await api.get<OptionsResult>('/api/v1/proxy-chains/options')
        if (!isCurrent()) return false
        options.value = {
          nodes: res.nodes || [],
          groups: res.groups || [],
          subscriptions: res.subscriptions || [],
        }
        optionsLoaded.value = true
        syncedAt.value.options = new Date().toISOString()
        return true
      } catch (err: any) {
        if (isCurrent()) optionsError.value = displayText(err?.message || uiText('候选对象读取失败，请刷新后重试', 'Unable to load eligible options; refresh and retry'))
        return false
      } finally {
        if (isCurrent()) optionsLoading.value = false
      }
    })
  }

  function loadEffects() {
    return effectRead.run('effects', async isCurrent => {
      effectsLoading.value = true
      try {
        const res = await api.get<EffectsResult>('/api/v1/proxy-chains/effects')
        if (!isCurrent()) return false
        effectsError.value = null
        effects.value = res.effects || []
        nodes.value = res.nodes || []
        effectsVersion.value = res.version
        effectsLoaded.value = true
        syncedAt.value.effects = new Date().toISOString()
        return true
      } catch (err: any) {
        if (isCurrent()) effectsError.value = displayText(err?.message || 'Failed to load resolved chain effects')
        return false
      } finally {
        if (isCurrent()) effectsLoading.value = false
      }
    })
  }

  async function loadAll() {
    const results = await Promise.all([loadBindings(), loadOptions(), loadEffects()])
    return results.every(Boolean)
  }

  /**
   * Toggles enabled state for a specific binding row via PUT /api/v1/proxy-chains/{id}.
   * Guarded against rapid double-clicks.
   * If update fails, local state is NEVER optimistically flipped.
   */
  async function toggleEnabled(binding: ProxyChainBinding) {
    if (rowBusy.value[binding.id]) return
    rowBusy.value[binding.id] = true
    rowError.value[binding.id] = null

    const newEnabled = !binding.enabled

    try {
      const res = await api.put<{ binding: ProxyChainBinding; version: string }>(
        `/api/v1/proxy-chains/${encodeURIComponent(binding.id)}`,
        {
          binding: {
            id: binding.id,
            target_type: binding.target_type,
            target_id: binding.target_id,
            dialer_type: binding.dialer_type,
            dialer_id: binding.dialer_id,
            enabled: newEnabled,
            sort_order: binding.sort_order,
            note: binding.note,
            revision: binding.revision,
          },
          config_version: configVersion.value,
          expected_revision: binding.revision,
        }
      )

      acceptWrite()
      // Replace binding in array
      const idx = bindings.value.findIndex((b) => b.id === binding.id)
      if (idx !== -1) {
        bindings.value[idx] = res.binding
      }
      configVersion.value = res.version

      toastStore.push({
        tone: 'success',
        duration: 3000,
        message: newEnabled
          ? uiText('链式代理已启用', 'Proxy chain enabled')
          : uiText('链式代理已停用', 'Proxy chain disabled'),
      })

      // Refresh effects
      void loadEffects()
    } catch (err: any) {
      // Revert / do not fake success!
      const msg = displayText(err?.message || 'Failed to toggle chain status')
      rowError.value[binding.id] = msg
      toastStore.push({
        tone: 'error',
        duration: 5000,
        title: uiText('切换启用状态失败', 'Toggle Status Failed'),
        message: msg,
      })
    } finally {
      rowBusy.value[binding.id] = false
    }
  }

  function openDeleteConfirm(binding: ProxyChainBinding) {
    bindingToDelete.value = binding
    deleteError.value = null
    isDeleteModalOpen.value = true
  }

  function closeDeleteConfirm() {
    if (deleteLoading.value) return
    isDeleteModalOpen.value = false
    bindingToDelete.value = null
    deleteError.value = null
  }

  async function confirmDelete(): Promise<boolean> {
    if (!bindingToDelete.value || deleteLoading.value) return false
    deleteLoading.value = true
    deleteError.value = null

    const id = bindingToDelete.value.id
    const rev = bindingToDelete.value.revision

    try {
      const res = await api.delete<{ version: string }>(
        `/api/v1/proxy-chains/${encodeURIComponent(id)}`,
        {
          body: {
            config_version: configVersion.value,
            expected_revision: rev,
          } as any,
        }
      )

      acceptWrite()
      bindings.value = bindings.value.filter((b) => b.id !== id)
      configVersion.value = res.version
      isDeleteModalOpen.value = false
      bindingToDelete.value = null

      toastStore.push({
        tone: 'success',
        duration: 3000,
        message: uiText('链式代理绑定已删除', 'Proxy chain binding deleted'),
      })

      void loadEffects()
      return true
    } catch (err: any) {
      // Preserve error for user inspection (e.g. 422 chain_cycle)
      deleteError.value = displayText(err?.message || 'Failed to delete chain binding')
      return false
    } finally {
      deleteLoading.value = false
    }
  }

  function onBindingSaved(savedBinding: ProxyChainBinding, newVersion: string) {
    acceptWrite()
    const idx = bindings.value.findIndex((b) => b.id === savedBinding.id)
    if (idx !== -1) {
      bindings.value[idx] = savedBinding
    } else {
      bindings.value.push(savedBinding)
    }
    configVersion.value = newVersion
    void loadEffects()
    toastStore.push({
      tone: 'success',
      duration: 3000,
      message: uiText('链式代理配置已保存', 'Proxy chain binding saved'),
    })
  }

  return {
    syncedAt,
    bindings,
    configVersion,
    loading,
    error,
    options,
    optionsLoading,
    optionsLoaded,
    optionsError,
    effects,
    nodes,
    effectsLoading,
    effectsLoaded,
    effectsVersion,
    effectsError,
    rowBusy,
    rowError,
    isDeleteModalOpen,
    bindingToDelete,
    deleteLoading,
    deleteError,
    loadBindings,
    loadOptions,
    loadEffects,
    loadAll,
    toggleEnabled,
    openDeleteConfirm,
    closeDeleteConfirm,
    confirmDelete,
    onBindingSaved,
  }
}

export type UseChainsReturn = ReturnType<typeof useChains>
