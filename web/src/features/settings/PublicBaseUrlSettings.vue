<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ArrowPathIcon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'
import { useServerSettings } from './useServerSettings'
import SettingsPanel from './SettingsPanel.vue'
import SettingsSaveStatus from './SettingsSaveStatus.vue'

const publicBaseUrl = ref('')
const state = useServerSettings({
  section: 'connection',
  read: () => api.get<{ public_base_url: string }>('/api/v1/settings/public-base-url'),
  apply: value => {
    if (!value || typeof value.public_base_url !== 'string') throw new Error(uiText('服务端返回的公网访问地址无效', 'The server returned an invalid public base URL.'))
    publicBaseUrl.value = value.public_base_url
  },
  snapshot: () => publicBaseUrl.value,
})
const errorMessage = computed(() => state.error.value)

function suggestOrigin() {
  if (typeof window !== 'undefined' && window.location?.origin) publicBaseUrl.value = window.location.origin
}

async function savePublicBaseUrl() {
  const saved = await state.save(() => api.put<{ public_base_url: string }>('/api/v1/settings/public-base-url', {
    public_base_url: publicBaseUrl.value.trim(),
  }))
  if (saved) toastStore.push({ message: uiText('公网访问基准地址已保存', 'Public base URL saved'), tone: 'success' })
}

onMounted(() => { void state.load() })
</script>

<template>
  <SettingsPanel data-testid="public-base-url-settings" :title="uiText('对外访问地址', 'Public address')" :description="uiText('客户端订阅链接使用此地址。请填写客户端能够访问的可信地址。', 'Client subscription links use this address. Choose a trusted address your clients can reach.')">

      <SettingsSaveStatus :loaded="state.loaded.value" :dirty="state.dirty.value" :saving="state.saving.value" :loading="state.loading.value" :read-failed="state.readFailed.value" />
      <div v-if="errorMessage" role="alert" class="alert alert-error text-xs flex flex-wrap items-center justify-between gap-2">
        <span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(errorMessage) }}</span>
        <button type="button" class="btn btn-xs btn-ghost gap-1" :disabled="state.busy.value" @click="state.load">
          <ArrowPathIcon class="w-3.5 h-3.5" /><span>{{ t('common.retry') }}</span>
        </button>
      </div>
      <div v-if="!state.loaded.value && !state.busy.value && !errorMessage" class="flex justify-end">
        <button type="button" class="btn btn-sm btn-outline" @click="state.load">{{ t('common.retry') }}</button>
      </div>

      <form v-if="state.loaded.value" @submit.prevent="savePublicBaseUrl">
      <fieldset :disabled="state.busy.value || state.readFailed.value" class="min-w-0 space-y-3">
        <label for="settings-public-base-url" class="text-sm font-medium block">{{ uiText('公网访问基准地址', 'Public base URL') }}</label>
        <div class="flex flex-col sm:flex-row gap-2">
          <input id="settings-public-base-url" v-model="publicBaseUrl" type="text" autocomplete="url" inputmode="url" spellcheck="false" data-testid="settings-public-base-url-input" class="input input-sm w-full min-w-0 min-h-8 shrink-0 sm:flex-1 font-mono text-xs" placeholder="https://sub.example.com" :disabled="state.busy.value" />
          <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="settings-suggest-origin-btn" :disabled="state.busy.value" @click="suggestOrigin">{{ uiText('填入当前地址建议', 'Use Current Origin') }}</button>
        </div>
        <div class="flex flex-wrap gap-2 border-t border-[var(--csp-border)] pt-3">
          <button type="submit" class="btn btn-sm btn-primary gap-1.5" data-testid="settings-save-public-base-url-btn" :disabled="state.busy.value || !state.dirty.value">
            <span v-if="state.saving.value" class="loading loading-spinner loading-xs" /><span>{{ uiText('保存配置', 'Save Configuration') }}</span>
          </button>
          <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="settings-reload-public-base-url" @click="state.load">{{ uiText('重新读取', 'Reload') }}</button>
        </div>
      </fieldset>
      </form>
  </SettingsPanel>
</template>
