<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { t } from '@/locale'
import { Notice } from '@/ui'
import Preferences from '@/ui/Preferences.vue'
import { useLayer } from '@/ui/layers'
import { login, refreshSession, session } from './session'

const root = ref<HTMLElement | null>(null)
const field = ref<HTMLInputElement | null>(null)
const input = ref('')
const failure = computed(() => {
  switch (session.failure) {
    case 'invalid': return t('令牌无效，请重新输入。','Invalid token. Try again.')
    case 'logout': return t('本地已锁定，未能确认服务端会话已结束。请清除此站点的 Cookie。','Locked locally. Sign-out could not be confirmed. Clear this site’s cookies.')
    case 'cookie': return t('未建立会话，请允许本站使用 Cookie 后重试。','No session established. Allow cookies for this site and retry.')
    case 'login': return t('无法登录，请检查连接后重试。','Sign-in failed. Check your connection and try again.')
  }
  return ''
})
useLayer(root, () => {})
watch(() => session.phase, async phase => {
  input.value = ''
  await nextTick()
  if (phase === 'locked') field.value?.focus()
})
async function submit() {
  if (session.busy || !input.value.trim()) return
  const request = login(input.value)
  input.value = ''
  await request
  await nextTick()
  field.value?.focus()
}
</script>

<template>
  <Teleport to="body">
    <div v-if="session.phase !== 'ready'" ref="root" role="dialog" aria-modal="true" aria-labelledby="gate-title" class="session-shield" tabindex="-1">
      <header class="global-bar"><strong class="brand">CSP <span>Control Plane</span></strong><div class="preferences"><Preferences /></div></header>
      <section class="access">
        <svg aria-hidden="true" class="access-symbol" viewBox="0 0 24 24">
          <rect x="4" y="10" width="16" height="11" rx="3"/><path d="M7 10V7a5 5 0 0 1 10 0v3M12 14v3"/>
        </svg>
        <h1 id="gate-title">{{ session.expired ? t('重新登录','Sign in again') : t('管理控制台','Management console') }}</h1>
        <p v-if="session.phase === 'checking'" role="status">{{ t('正在检查访问权限…','Checking access…') }}</p>
        <Notice v-else-if="session.phase === 'failed'" tone="error" @retry="refreshSession">{{ t('无法确认访问权限，请检查服务连接。','Unable to check access. Check the service connection.') }}</Notice>
        <form v-else class="stack" :aria-busy="session.busy" @submit.prevent="submit">
          <p v-if="session.expired">{{ t('会话已失效。当前页面仍保留，登录后请检查上次操作的结果。','Your session expired. The page is preserved. Check the last operation after signing in.') }}</p>
          <label class="field">
            {{ t('管理员令牌','Administrator token') }}
            <input ref="field" v-model="input" data-initial type="password" autocomplete="current-password" required :disabled="session.busy" :aria-invalid="session.failure === 'invalid'" spellcheck="false">
          </label>
          <Notice v-if="failure" tone="error">{{ failure }}</Notice>
          <button class="primary" :disabled="session.busy || !input.trim()" type="submit">
            {{ session.busy ? t('正在处理…','Working…') : t('登录','Sign in') }}
          </button>
        </form>
      </section>
    </div>
  </Teleport>
</template>
