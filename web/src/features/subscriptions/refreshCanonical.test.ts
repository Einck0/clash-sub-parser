// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import canonical from '../../../../test/fixtures/refresh-canonical.json'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import { defaultConfig, defaultPolicy, useSubscriptions, type SubscriptionRecord } from './useSubscriptions'

afterEach(() => { vi.restoreAllMocks(); toastStore.clear() })

it('consumes the shared Go-encoded canonical counters and preserves partial outcome when readback fails', async () => {
  setLocale('zh-CN')
  const post = vi.spyOn(api, 'post').mockResolvedValue(canonical.data)
  vi.spyOn(api, 'get').mockRejectedValue(new Error('readback unavailable'))
  const state = useSubscriptions()
  const source: SubscriptionRecord = { id: 'sub-contract', name: 'Fixture', enabled: true,
    source_url_secret_ref: '', revision: 'r1', created_at: '', updated_at: '', config: defaultConfig(), refresh_policy: defaultPolicy() }
  await state.refresh(source)
  const result = state.refreshResults.value[source.id]
  expect(result.summary?.parsed_count).toBe(7)
  expect(result.summary?.valid_count).toBe(3)
  expect(result.summary?.outcome).toBe('partial')
  expect(result.message).toContain('解析 7')
  expect(result.message).toContain('有效 3')
  expect(result.tone).toBe('warning')
  expect(result.readbackPending).toBe(true)
  expect(post).toHaveBeenCalledTimes(1)
})
