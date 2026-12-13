<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { ArrowPathIcon, ExclamationTriangleIcon, EyeIcon, EyeSlashIcon, TrashIcon } from '@heroicons/vue/24/outline'
import { t, uiText } from '../../locales'
import { displayText } from '../../utils/displayNames'
import SettingsPanel from './SettingsPanel.vue'
import { useAuthSettings, type UseAuthSettingsReturn } from './useAuthSettings'
import { useSettingsDraft } from './useSettingsDraft'

const props = defineProps<{ auth?: UseAuthSettingsReturn }>()
const auth = props.auth ?? useAuthSettings()
const { authSettings, authMode, settingsConfirmed, settingsError, isBusy, isDirty, inputToken, storedToken, showStoredToken } = auth
const locked = computed(() => !settingsConfirmed.value || isBusy.value)
const visibilityLabel = computed(() => t(showStoredToken.value ? 'settings.hideToken' : 'settings.showToken'))
useSettingsDraft(isDirty, 'security')

function conceal() { showStoredToken.value = false }
function onKey(event: KeyboardEvent) { if (event.key === 'Escape') conceal() }
onMounted(() => {
  window.addEventListener('blur', conceal)
  window.addEventListener('keydown', onKey)
  document.addEventListener('visibilitychange', conceal)
})
onUnmounted(() => {
  window.removeEventListener('blur', conceal)
  window.removeEventListener('keydown', onKey)
  document.removeEventListener('visibilitychange', conceal)
  conceal()
})
</script>

<template>
  <div data-testid="auth-security-settings">
    <div role="note" class="alert-warning flex items-start gap-2 rounded-lg bg-warning/10 p-3 text-[13px] text-warning" data-testid="node-credentials-warning">
      <ExclamationTriangleIcon class="size-5 shrink-0" aria-hidden="true" />
      <span>{{ t('settings.nodeCredentialsWarning') }}</span>
    </div>
    <SettingsPanel data-testid="auth-switches" :title="t('settings.protectionTitle')">
      <template #summary>
        <p v-if="settingsConfirmed" data-testid="export-mode-badge" class="text-[13px] text-[var(--csp-text-muted)]">
          {{ t('settings.exportMode') }}: {{ t(authSettings?.export_mode === 'open' ? 'settings.exportOpen' : 'settings.exportProtected') }}
        </p>
        <p v-if="authSettings?.admin_auth_enabled && !authSettings.token_configured" class="text-warning">{{ t('settings.zeroConfigWarning') }}</p>
      </template>
      <div v-if="settingsError" role="alert" class="flex flex-wrap items-center justify-between gap-2 text-error">
        <p>{{ displayText(settingsError) }}</p>
        <button type="button" class="btn csp-btn-subtle btn-sm" data-testid="reload-auth-settings" :disabled="isBusy || authMode === 'loading'" @click="auth.probeAuthMode">
          <ArrowPathIcon class="size-4" />{{ uiText('重新读取', 'Reload') }}
        </button>
      </div>
      <p v-if="authMode === 'loading'" role="status">{{ t('common.loading') }}</p>
      <fieldset v-if="authSettings" :disabled="locked" class="min-w-0">
        <label class="csp-ledger-row flex items-center justify-between gap-4 py-3">
          <span class="min-w-0">
            <span class="block font-medium">{{ t('settings.adminProtection') }}</span>
            <span class="text-[13px] text-[var(--csp-text-muted)]">{{ uiText('关闭后，任何人都能进入控制台并调用管理接口。', 'When off, anyone can access the console and management API.') }}</span>
          </span>
          <input v-model="auth.adminEnabled.value" data-testid="admin-auth-switch" type="checkbox" class="toggle toggle-primary shrink-0" />
        </label>
        <label class="csp-ledger-row flex items-center justify-between gap-4 py-3">
          <span class="min-w-0">
            <span class="block font-medium">{{ t('settings.exportProtection') }}</span>
            <span class="text-[13px] text-[var(--csp-text-muted)]">{{ uiText('关闭后，订阅链接与节点导出将公开。', 'When off, subscription links and node exports become public.') }}</span>
          </span>
          <input v-model="auth.exportEnabled.value" data-testid="export-auth-switch" type="checkbox" class="toggle toggle-primary shrink-0" />
        </label>
        <p v-if="!auth.exportEnabled.value" class="text-warning text-[13px]">{{ t('settings.publicWarning') }}</p>
      </fieldset>
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" class="btn btn-primary btn-sm" data-testid="save-auth-switches-btn" :disabled="locked" @click="auth.saveSwitches">
          <span v-if="auth.isSavingSwitches.value" class="loading loading-spinner loading-xs" />{{ t('settings.saveAndApply') }}
        </button>
        <span v-if="isDirty" class="text-xs text-warning" role="status">{{ uiText('未保存', 'Unsaved') }}</span>
      </div>
    </SettingsPanel>

    <SettingsPanel data-testid="token-config-card" :title="t('settings.tokenConfigTitle')" :description="t('settings.tokenConfigSubtitle')">
      <div class="csp-control-surface space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2 text-[13px]">
          <span>{{ t('settings.currentToken') }}</span>
          <span data-testid="token-status-badge" :class="{ 'text-success': settingsConfirmed && authSettings?.token_configured }">
            {{ !settingsConfirmed ? '—' : t(authSettings?.token_configured ? 'settings.tokenStatusActive' : 'settings.tokenStatusNotConfigured') }}
          </span>
        </div>
        <div class="flex min-h-11 items-center justify-between gap-2 text-[13px]">
          <span data-testid="stored-token-display" class="min-w-0 [overflow-wrap:anywhere]" :class="{ 'font-mono select-all': storedToken && settingsConfirmed }">
            {{ settingsConfirmed ? auth.displayToken.value : uiText('服务端令牌状态未确认', 'Server token status unconfirmed') }}
          </span>
          <button v-if="storedToken && settingsConfirmed" type="button" class="btn btn-ghost btn-circle size-11 shrink-0" data-testid="toggle-token-visibility-btn"
            :disabled="locked" :title="visibilityLabel" :aria-label="visibilityLabel" :aria-pressed="showStoredToken" @click="auth.toggleTokenVisibility">
            <EyeSlashIcon v-if="showStoredToken" class="size-5" /><EyeIcon v-else class="size-5" />
          </button>
        </div>
      </div>
      <form class="space-y-2" @submit.prevent="auth.saveToken">
        <label for="new-token-input" class="block font-medium">{{ t('settings.setNewToken') }}</label>
        <div class="flex flex-col sm:flex-row gap-2">
          <input id="new-token-input" v-model="inputToken" data-testid="settings-token-input" type="password" :disabled="locked"
            class="input input-sm w-full min-w-0 min-h-8 shrink-0 sm:flex-1 font-mono text-xs" :placeholder="t('settings.tokenPlaceholder')"
            autocomplete="new-password" spellcheck="false" aria-describedby="token-change-effect" />
          <div class="flex flex-wrap gap-2">
            <button type="submit" class="btn btn-primary btn-sm" data-testid="save-token-btn" :disabled="locked || !inputToken.trim()">
              <span v-if="auth.isSavingToken.value" class="loading loading-spinner loading-xs" />{{ t('settings.saveToken') }}
            </button>
            <button type="button" class="btn btn-ghost btn-sm text-error" data-testid="clear-token-btn"
              :disabled="locked || !authSettings?.token_configured" @click="auth.clearToken">
              <TrashIcon class="size-4" />{{ t('settings.clearToken') }}
            </button>
          </div>
        </div>
        <p id="token-change-effect" class="text-[13px] text-[var(--csp-text-muted)]">
          {{ uiText('更换或清空令牌会一并保存保护开关，并立即使现有管理会话和 CSRF 令牌失效。', 'Replacing or clearing the token also saves both switches and immediately invalidates existing admin sessions and CSRF tokens.') }}
        </p>
      </form>
    </SettingsPanel>

    <SettingsPanel data-testid="connection-test-card" :title="t('settings.testConnectionTitle')" :description="t('settings.testConnectionSubtitle')">
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="test-connection-btn" :disabled="isBusy" @click="auth.testConnection">
          <ArrowPathIcon class="size-4" :class="{ 'animate-spin': auth.isTesting.value }" />{{ t('settings.testConnection') }}
        </button>
        <p v-if="auth.isTesting.value || auth.connectionStatus.value !== 'idle'" role="status" data-testid="connection-result"
          :class="{ 'text-success': auth.connectionStatus.value === 'success', 'text-error': auth.connectionStatus.value === 'error' }">
          {{ displayText(auth.connectionMessage.value) }}
        </p>
      </div>
    </SettingsPanel>
  </div>
</template>
