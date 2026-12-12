<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { ArrowRightIcon, EyeIcon, EyeSlashIcon, LockClosedIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../../locales'
import { displayText } from '../../utils/displayNames'
import { useAuth } from './useAuth'

const { login, clearStoredToken, errorMessage } = useAuth()
const input = ref<HTMLInputElement>()
const token = ref('')
const revealed = ref(false)
const action = ref<'login' | 'reset' | null>(null)
const busy = computed(() => action.value !== null)
const error = computed(() => displayText(errorMessage.value))
const visibilityLabel = computed(() => revealed.value ? uiText('隐藏令牌', 'Hide token') : uiText('显示令牌', 'Show token'))

function conceal() { revealed.value = false }
onMounted(() => {
  input.value?.focus()
  window.addEventListener('blur', conceal)
  document.addEventListener('visibilitychange', conceal)
})
onUnmounted(() => {
  window.removeEventListener('blur', conceal)
  document.removeEventListener('visibilitychange', conceal)
})

async function submit(kind: 'login' | 'reset') {
  if (busy.value) return
  action.value = kind
  conceal()
  try {
    if (kind === 'reset') {
      token.value = ''
      await clearStoredToken()
    } else if (await login(token.value)) token.value = ''
  } finally {
    action.value = null
    await nextTick()
    if (document.activeElement === document.body) input.value?.focus()
  }
}
</script>

<template>
  <form data-testid="auth-gate" class="csp-data-surface w-full max-w-[26rem] p-5 sm:p-8" aria-labelledby="login-title"
        :aria-busy="busy" @submit.prevent="submit('login')" @keydown.esc="conceal">
    <LockClosedIcon class="size-7 mb-4 text-primary" />
    <h1 id="login-title" class="text-2xl font-medium mb-7">{{ uiText('登录控制台', 'Sign in to the console') }}</h1>
    <label for="auth-gate-token-input" class="block font-medium mb-2">{{ uiText('管理员令牌', 'Administrator token') }}</label>
    <div class="input w-full flex items-center gap-1 h-12 pr-1">
      <input id="auth-gate-token-input" ref="input" v-model="token" data-testid="auth-gate-token-input"
             :type="revealed ? 'text' : 'password'" autocomplete="current-password" autocapitalize="off" autocorrect="off"
             spellcheck="false" :disabled="busy" :aria-invalid="!!error" :aria-describedby="error ? 'login-error' : undefined"
             class="min-w-0 flex-1 text-base" :placeholder="uiText('请输入管理员令牌', 'Enter your administrator token')" />
      <button type="button" class="btn btn-ghost btn-circle size-10" data-testid="auth-gate-toggle-visibility"
              :disabled="busy" :aria-pressed="revealed" :aria-label="visibilityLabel" :title="visibilityLabel" @click="revealed = !revealed">
        <component :is="revealed ? EyeSlashIcon : EyeIcon" class="size-5" />
      </button>
    </div>
    <p v-if="error" id="login-error" data-testid="auth-gate-error" role="alert" class="mt-3 text-error whitespace-pre-wrap [overflow-wrap:anywhere]">{{ error }}</p>
    <button type="submit" class="btn btn-primary w-full mt-6 h-11" data-testid="auth-gate-submit" :disabled="busy">
      {{ action === 'login' ? uiText('正在验证…', 'Verifying…') : uiText('登录', 'Sign in') }}
      <span v-if="action === 'login'" class="loading loading-xs" />
      <ArrowRightIcon v-else class="size-4" />
    </button>
    <button type="button" class="w-full min-h-11 mt-2 text-[13px] text-[var(--csp-text-muted)] hover:text-error disabled:opacity-60"
            data-testid="auth-gate-reset" :disabled="busy" :aria-busy="action === 'reset'" @click="submit('reset')">
      {{ action === 'reset' ? uiText('正在检查…', 'Checking…') : uiText('清除此设备上的令牌', 'Clear token on this device') }}
    </button>
  </form>
</template>
