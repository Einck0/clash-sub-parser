import { computed, onScopeDispose, ref, type InjectionKey } from 'vue'
import { api } from '../api/client'
import { createPageCollector } from './pageCollector'
import { uiText } from '../locales/redesign'
import { displayName } from '../utils/displayNames'

type SubscriptionOption = { id: string; name?: string; enabled?: boolean }

// One owner per editor, never a global cache. Saved conditions can refer to
// disabled subscriptions; manual node candidates must use enabled ones only.
export function useSubscriptionOptions(scope: 'all' | 'enabled') {
  const status = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const entries = ref<{ id: string; name: string }[]>([])
  const options = computed(() => entries.value.map(({ id, name }, index) => ({
    id, label: name || uiText(`未命名订阅 ${index + 1}`, `Unnamed subscription ${index + 1}`),
  })))
  const ids = computed(() => new Set(entries.value.map(entry => entry.id)))
  const request = new AbortController()
  onScopeDispose(() => request.abort())

  async function load() {
    if (request.signal.aborted || status.value === 'loading' || status.value === 'ready') return
    status.value = 'loading'
    const enabled = scope === 'enabled'
    const collector = createPageCollector<SubscriptionOption>(item => item.id, () => 'Incomplete subscription list')
    try {
      for (let page = 1; ; page++) {
        const res = await api.get<{ items: SubscriptionOption[]; total: number }>('/api/v1/subscriptions', {
          params: { page, page_size: 100, ...(enabled ? { enabled_only: 'true' } : {}) }, signal: request.signal,
        })
        if (request.signal.aborted) return
        // Do not retain full subscription records while collecting later pages.
        const items = res.items.map(({ id, name, enabled }) => ({ id, name, enabled }))
        if (collector.append(items, res.total)) break
      }
      entries.value = collector.items.filter(item => !enabled || item.enabled !== false).map(({ id, name }) => {
        const label = displayName(name, '', id)
        return { id, name: /:\/\/|\bwww\./i.test(label) ? '' : label }
      })
      status.value = 'ready'
    } catch {
      // The UI uses a localized retry message, never a raw source URL or error.
      if (!request.signal.aborted) status.value = 'error'
    }
  }

  return { status, options, ids, load }
}

export const filterSubscriptionsKey: InjectionKey<ReturnType<typeof useSubscriptionOptions>> = Symbol('filter-subscriptions')
