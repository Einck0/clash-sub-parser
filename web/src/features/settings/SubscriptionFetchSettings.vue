<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ArrowPathIcon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'
import { toastStore } from '../../ui/toast'
import SettingsPanel from './SettingsPanel.vue'
import SettingsSaveStatus from './SettingsSaveStatus.vue'
import { useServerSettings } from './useServerSettings'

type Mode = 'environment' | 'direct' | 'proxy'

interface FetchSettings {
  user_agent: string
  mode: Mode
  effective_mode: 'direct' | 'proxy'
  effective_source: string
  configured_proxy_endpoint: string
  effective_proxy_endpoint: string
  credentials_present: boolean
  effective_credentials_present: boolean
}

const settings = ref<FetchSettings | null>(null)
const mode = ref<Mode>('environment')
const userAgent = ref('')
const proxyURL = ref('')
const clearProxy = ref(false)
const state = useServerSettings<FetchSettings>({
  section: 'connection',
  read: () => api.get<FetchSettings>('/api/v1/settings/subscription-fetch'),
  apply,
  snapshot: () => ({ mode: mode.value, userAgent: userAgent.value, hasReplacement: proxyURL.value.length > 0, clear: clearProxy.value }),
})
const { loaded, loading, saving, error, readFailed } = state
const busy = computed(() => loading.value || saving.value)
const load = state.load

function apply(value: FetchSettings) {
  if (
    !value ||
    typeof value.user_agent !== 'string' || !value.user_agent.trim() ||
    !['environment', 'direct', 'proxy'].includes(value.mode) ||
    !['direct', 'proxy'].includes(value.effective_mode) ||
    typeof value.credentials_present !== 'boolean' ||
    typeof value.effective_credentials_present !== 'boolean' ||
    typeof value.effective_source !== 'string' ||
    typeof value.configured_proxy_endpoint !== 'string' ||
    typeof value.effective_proxy_endpoint !== 'string'
  ) {
    throw new Error(t('settings.fetchInvalidResponse'))
  }
  settings.value = value
  mode.value = value.mode
  userAgent.value = value.user_agent
  proxyURL.value = ''
  clearProxy.value = false
}

async function save(reset = false) {
  if (!settings.value || busy.value) return
  const payload: { mode: Mode; user_agent?: string; proxy_url?: string; clear_proxy_url?: boolean } = {
    mode: reset ? 'environment' : mode.value,
  }
  if (!reset) {
    if (userAgent.value !== settings.value.user_agent) payload.user_agent = userAgent.value.trim()
    if (clearProxy.value) payload.clear_proxy_url = true
    else if (proxyURL.value.trim()) payload.proxy_url = proxyURL.value.trim()
  }
  if (await state.save(() => api.put<FetchSettings>('/api/v1/settings/subscription-fetch', payload))) {
    toastStore.push({ message: t('settings.fetchSaved'), tone: 'success' })
  }
}

onMounted(() => { void load() })
</script>

<template>
  <SettingsPanel data-testid="subscription-fetch-settings" :title="t('settings.fetchTitle')" :description="t('settings.fetchDescription')">
      <SettingsSaveStatus :loaded="loaded" :dirty="state.dirty.value" :saving="saving" :loading="loading" :read-failed="readFailed" />

      <div v-if="error" role="alert" class="alert alert-error text-xs flex flex-wrap items-center justify-between gap-2" data-testid="fetch-settings-error">
        <span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(error) }}</span>
        <button type="button" class="btn btn-xs btn-ghost gap-1" :disabled="busy" @click="load">
          <ArrowPathIcon class="w-3.5 h-3.5" />
          <span>{{ t('common.refresh') }}</span>
        </button>
      </div>

      <button v-if="!loading && !settings && !error" class="btn btn-sm btn-outline gap-1.5" @click="load">
        <ArrowPathIcon class="w-4 h-4" />
        <span>{{ t('common.refresh') }}</span>
      </button>

      <form v-if="loaded && settings" @submit.prevent="save()">
      <fieldset :disabled="busy || readFailed" class="space-y-4 min-w-0">
        <div class="grid gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div class="space-y-1.5 min-w-0">
          <label for="fetch-mode" class="text-xs font-semibold text-base-content/80 block">{{ t('settings.fetchMode') }}</label>
          <select id="fetch-mode" v-model="mode" class="select select-sm w-full" :disabled="saving" data-testid="fetch-mode">
            <option value="environment">{{ t('settings.fetchEnvironment') }}</option>
            <option value="direct">{{ t('settings.fetchDirect') }}</option>
            <option value="proxy">{{ t('settings.fetchProxy') }}</option>
          </select>
        </div>

        <div class="text-xs space-y-2 rounded-lg bg-[var(--csp-surface-muted)] p-3 min-w-0" aria-live="polite">
          <p>
            {{ t('settings.fetchEffective') }}:
            <span class="font-mono font-semibold text-primary break-all" data-testid="fetch-effective">
              {{ settings.effective_proxy_endpoint || t('settings.fetchDirect') }}
            </span>
          </p>
          <p class="text-base-content/70">
            {{ t('settings.fetchSource') }}:
            <span class="font-medium">
              {{ settings.effective_source === 'environment' ? t('settings.fetchEnvironment') : settings.effective_source === 'direct' ? t('settings.fetchDirect') : t('settings.fetchProxy') }}
            </span>
          </p>
          <p v-if="settings.configured_proxy_endpoint" class="text-base-content/70 break-all">
            {{ t('settings.fetchConfigured') }}: {{ settings.configured_proxy_endpoint }} ·
            <span class="font-medium">{{ settings.credentials_present ? t('settings.fetchCredentialsPresent') : t('settings.fetchNoCredentials') }}</span>
          </p>
        </div>
        </div>

        <div class="space-y-1.5 min-w-0">
          <label for="fetch-user-agent" class="block text-xs font-semibold text-base-content/80">{{ uiText('默认 User-Agent', 'Default User-Agent') }}</label>
          <input id="fetch-user-agent" v-model="userAgent" class="input input-sm w-full min-w-0 font-mono text-xs" maxlength="256" autocomplete="off" spellcheck="false" aria-describedby="fetch-ua-hint" data-testid="fetch-user-agent" />
          <p id="fetch-ua-hint" class="text-xs text-base-content/70">{{ uiText('留空并保存即可恢复 Clash Verge。仅填写客户端标识，不要填写地址或凭据。', 'Clear and save to restore Clash Verge. Use a client identifier only, never a URL or credentials.') }}</p>
        </div>
        <div class="space-y-1.5 w-full">
          <label for="fetch-proxy-url" class="text-xs font-semibold text-base-content/80 block">{{ t('settings.fetchReplacement') }}</label>
          <input
            id="fetch-proxy-url"
            v-model="proxyURL"
            type="password"
            autocomplete="new-password"
            spellcheck="false"
            class="input input-sm w-full min-w-0 font-mono text-xs"
            :disabled="saving || clearProxy"
            placeholder="http://proxy.example:7890"
            data-testid="fetch-proxy-url"
          />
          <span class="text-xs text-base-content/60 mt-1 block">{{ t('settings.fetchRetainHint') }}</span>
        </div>

        <label class="flex items-center min-h-11 gap-2 text-[13px] cursor-pointer select-none">
          <input
            v-model="clearProxy"
            type="checkbox"
            class="checkbox checkbox-sm checkbox-primary"
            :disabled="saving"
            data-testid="fetch-clear-proxy"
          />
          <span>{{ t('settings.fetchClear') }}</span>
        </label>

        <div class="flex flex-wrap gap-2 border-t border-[var(--csp-border)] pt-3">
          <button
            type="submit"
            class="btn btn-primary btn-sm gap-1.5"
            :disabled="saving"
            data-testid="fetch-save"
          >
            <span v-if="saving" class="loading loading-spinner loading-xs" />
            <span>{{ saving ? t('settings.filterSaving') : t('settings.saveAndApply') }}</span>
          </button>
          <button
            type="button"
            class="btn csp-btn-subtle btn-sm"
            :disabled="saving"
            data-testid="fetch-reset"
            @click="save(true)"
          >
            {{ t('settings.fetchReset') }}
          </button>
          <button type="button" class="btn btn-ghost btn-sm" data-testid="fetch-reload" @click="load">{{ uiText('重新读取', 'Reload') }}</button>
        </div>

        <p class="text-xs text-base-content/60 leading-relaxed">{{ t('settings.fetchScope') }}</p>
      </fieldset>
      </form>
  </SettingsPanel>
</template>
