<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { GlobeAltIcon, ArrowPathIcon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'
import { useServerSettings } from './useServerSettings'
import SettingsSaveStatus from './SettingsSaveStatus.vue'

const publicBaseUrl = ref('')
const state = useServerSettings({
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
  <section class="csp-settings-section" data-testid="public-base-url-settings">
    <div class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-base-300/40 pb-3">
        <div class="flex items-center gap-2.5">
          <GlobeAltIcon class="w-5 h-5 text-primary" />
          <div>
            <h3 class="text-sm sm:text-base font-bold">{{ uiText('对外访问地址', 'Public address') }}</h3>
            <p class="text-xs text-base-content/60">{{ uiText('客户端订阅链接使用此地址。请填写客户端能够访问的可信地址。', 'Client subscription links use this address. Choose a trusted address your clients can reach.') }}</p>
          </div>
        </div>

      </div>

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

      <fieldset v-if="state.loaded.value" :disabled="state.busy.value || state.readFailed.value" class="space-y-2">
        <div class="flex flex-col sm:flex-row gap-2">
          <label for="settings-public-base-url" class="sr-only">{{ uiText('公网访问基准地址', 'Public base URL') }}</label>
          <input id="settings-public-base-url" v-model="publicBaseUrl" type="text" data-testid="settings-public-base-url-input" class="input input-sm w-full min-w-0 min-h-8 shrink-0 sm:flex-1 font-mono text-xs bg-base-100/80" placeholder="https://sub.example.com" :disabled="state.busy.value" />
          <button type="button" class="btn btn-sm btn-outline gap-1.5" data-testid="settings-suggest-origin-btn" :disabled="state.busy.value" @click="suggestOrigin">{{ uiText('填入当前地址建议', 'Use Current Origin') }}</button>
          <button type="button" class="btn btn-sm btn-primary gap-1.5" data-testid="settings-save-public-base-url-btn" :disabled="state.busy.value || !state.dirty.value" @click="savePublicBaseUrl">
            <span v-if="state.saving.value" class="loading loading-spinner loading-xs" /><span>{{ uiText('保存配置', 'Save Configuration') }}</span>
          </button>
        </div>
      </fieldset>
    </div>
  </section>
</template>
