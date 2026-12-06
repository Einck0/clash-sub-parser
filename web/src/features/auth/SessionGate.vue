<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiField from '../../shared/ui/UiField.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import PreferenceControls from '../../shared/ui/PreferenceControls.vue'
const { session } = useServices()
const { t } = useI18n()
const token = ref('')
const errorText = computed(() => session.failure.value ? t(`auth.${session.failure.value}`) : '')
async function signIn() {
  if (session.pending.value) return
  const input = token.value
  token.value = ''
  await session.login(input)
}
</script>
<template>
  <div class="access-page">
    <header class="access-brand"><strong>{{ t('app.name') }}</strong><span>{{ t('app.workspace') }}</span></header>
    <main class="access-panel">
      <h1>{{ t('auth.title') }}</h1>
      <p v-if="session.state.value === 'checking'" class="access-status" role="status">{{ t('auth.checking') }}</p>
      <template v-else>
        <p>{{ t('auth.intro') }}</p>
        <p v-if="errorText" class="access-status text-caution" role="alert">{{ errorText }}</p>
        <UiButton v-if="session.state.value === 'error'" @click="session.probe()">{{ t('auth.retry') }}</UiButton>
        <form v-else @submit.prevent="signIn">
          <UiField v-model="token" :label="t('auth.token')" type="password" name="token" autocomplete="current-password" autocapitalize="none" spellcheck="false" :disabled="session.pending.value" />
          <UiButton type="submit" variant="primary" :busy="session.pending.value">{{ t(session.pending.value ? 'auth.working' : 'auth.login') }}</UiButton>
          <p class="muted">{{ t('auth.privacy') }}</p>
        </form>
      </template>
      <PreferenceControls />
    </main>
  </div>
</template>
