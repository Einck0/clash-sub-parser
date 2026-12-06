<script setup lang="ts">
import { onMounted, onScopeDispose, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ConfigProvider } from 'reka-ui'
import AppShell from './AppShell.vue'
import SessionGate from '../features/auth/SessionGate.vue'
import UiButton from '../shared/ui/UiButton.vue'
import { useServices } from '../shared/services'
const { session } = useServices()
const { t, locale } = useI18n()
// Stable native gutters already reserve scrollbar space; avoid double compensation.
const compensateScrollbar = !(globalThis.CSS?.supports?.('scrollbar-gutter', 'stable') ?? false)
const router = useRouter()
const routeFailed = ref(false)
const removeError = router.onError(() => { routeFailed.value = true })
const removeAfter = router.afterEach((_to, _from, failure) => { if (!failure) routeFailed.value = false })
onScopeDispose(() => { removeError(); removeAfter() })
onMounted(() => { void session.probe() })
function reload() { window.location.reload() }
</script>
<template>
  <ConfigProvider :locale="locale" :scroll-body="compensateScrollbar">
    <AppShell v-if="session.state.value === 'ready'"><div v-if="routeFailed" class="route-error" role="alert"><p>{{ t('app.routeError') }}</p><UiButton @click="reload">{{ t('app.reload') }}</UiButton></div><RouterView v-else /></AppShell>
    <SessionGate v-else />
  </ConfigProvider>
</template>
