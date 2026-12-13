<script setup lang="ts">
import { onMounted, ref } from 'vue'
import SettingsPanel from './SettingsPanel.vue'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'
import { useServerSettings } from './useServerSettings'
import SettingsSaveStatus from './SettingsSaveStatus.vue'
import { displayText } from '../../utils/displayNames'

const probeTimeoutSeconds = ref(5)
const state = useServerSettings<{ probe_timeout_seconds: number }>({
  section: 'probe',
  read: () => api.get('/api/v1/settings/probe-timeout'),
  apply: value => {
    if (!value || !Number.isInteger(value.probe_timeout_seconds) || value.probe_timeout_seconds < 1 || value.probe_timeout_seconds > 30) {
      throw new Error(uiText('服务端返回的超时设置无效', 'The server returned invalid timeout settings.'))
    }
    probeTimeoutSeconds.value = value.probe_timeout_seconds
  },
  snapshot: () => probeTimeoutSeconds.value,
})
const { loading, saving, loaded, readFailed, error: errorMessage } = state
const fetchProbeTimeout = state.load

async function saveProbeTimeout() {
  if (!Number.isInteger(probeTimeoutSeconds.value) || probeTimeoutSeconds.value < 1 || probeTimeoutSeconds.value > 30) {
    errorMessage.value = uiText('探针探测超时必须是 1 到 30 秒之间的整数', 'Probe timeout must be an integer between 1 and 30 seconds.')
    toastStore.push({ message: errorMessage.value, tone: 'error' })
    return
  }
  if (await state.save(() => api.put<{ probe_timeout_seconds: number }>('/api/v1/settings/probe-timeout', {
    probe_timeout_seconds: probeTimeoutSeconds.value,
  }))) {
    toastStore.push({ message: uiText('探针探测超时已保存', 'Probe timeout saved'), tone: 'success' })
  }
}

onMounted(() => {
  void fetchProbeTimeout()
})
</script>

<template>
  <SettingsPanel data-testid="probe-timeout-settings" :title="uiText('探针探测超时 (秒)', 'Probe timeout (seconds)')" :description="uiText('设置单节点基础连通与出站握手的最大等待超时时间（范围 1~30 秒，默认 5 秒）。', 'Maximum wait for node connectivity and outbound handshakes (1–30 seconds, default 5).')">

      <SettingsSaveStatus :loaded="loaded" :dirty="state.dirty.value" :saving="saving" :loading="loading" :read-failed="readFailed" />
      <div class="space-y-2">
        <form v-if="loaded" novalidate @submit.prevent="saveProbeTimeout">
        <fieldset :disabled="loading || saving || readFailed" class="space-y-3 min-w-0">
          <label for="probe-timeout-input" class="block text-sm font-medium">{{ uiText('最大等待时间（秒）', 'Maximum wait (seconds)') }}</label>
          <div class="flex flex-col sm:flex-row gap-2">
          <input
            id="probe-timeout-input"
            v-model.number="probeTimeoutSeconds"
            type="number"
            min="1"
            max="30"
            data-testid="probe-timeout-input"
            placeholder="5"
            class="input input-sm w-full min-w-0 min-h-8 shrink-0 sm:flex-1 font-mono text-xs max-w-xs"
            :disabled="loading || saving"
          />
          </div>
          <div class="flex flex-wrap gap-2 border-t border-[var(--csp-border)] pt-3">
          <button
            type="submit"
            data-testid="save-probe-timeout-btn"
            class="btn btn-primary btn-sm text-xs font-semibold"
            :disabled="loading || saving"
          >
            <span v-if="saving" class="loading loading-spinner loading-xs" />
            <span>{{ uiText('保存超时设置', 'Save timeout') }}</span>
          </button>
          <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="reload-probe-timeout" @click="fetchProbeTimeout">{{ uiText('重新读取', 'Reload') }}</button>
          </div>
        </fieldset>
        </form>

        <div v-if="errorMessage" role="alert" class="text-xs text-error" data-testid="probe-timeout-error">
          <p class="whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(errorMessage) }}</p>
          <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || saving" @click="fetchProbeTimeout">{{ t('common.retry') }}</button>
        </div>
      </div>
  </SettingsPanel>
</template>
