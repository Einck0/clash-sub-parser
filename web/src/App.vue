<script setup lang="ts">
import { computed, onMounted, ref, watch, watchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { canLeave } from '@/draft'
import { t } from '@/locale'
import { clearNavigation, failedPage, listLocation, pageName, router, type Section } from '@/router'
import { Notice, Overlay } from '@/ui'
import Navigation from '@/ui/Navigation.vue'
import Preferences from '@/ui/Preferences.vue'
import AuthGate from '@/features/auth/AuthGate.vue'
import { logout, refreshSession, session } from '@/features/auth/session'

const route = useRoute()
const menu = ref(false)
const main = ref<HTMLElement | null>(null)
const section = computed(() => (route.meta.section || 'dashboard') as Section)
const detail = computed(() => route.params.id === 'new' ? t('新建','Create')
  : route.params.action === 'edit' ? t('编辑','Edit') : t('详情','Details'))
const title = computed(() => pageName(section.value))
watchEffect(() => { document.title = `${route.params.id ? `${detail.value} · ` : ''}${title.value} · CSP Control Plane` })
watch(() => route.fullPath, () => { menu.value = false })
watch(() => session.phase, phase => { if (phase !== 'ready') menu.value = false })
function leave() {
  if (!canLeave()) return
  clearNavigation()
  void logout()
}
onMounted(refreshSession)
</script>

<template>
  <div v-if="session.authenticated || session.expired" class="workspace" :class="{ locked: !session.authenticated }">
    <a class="skip-link" href="#content" @click.prevent="main?.focus()">{{ t('跳至内容','Skip to content') }}</a>
    <header class="global-bar">
      <button type="button" class="square ghost menu-toggle" :aria-expanded="menu" :aria-label="t('打开导航','Open navigation')" @click="menu = true">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2 5h20M2 12h20M2 19h20"/></svg>
      </button>
      <RouterLink class="brand" to="/dashboard">
        <svg aria-hidden="true" viewBox="0 0 28 28"><path d="M22 5H10a5 5 0 0 0-5 5v8a5 5 0 0 0 5 5h12M12 14h10" /></svg>
        CSP <span>Control Plane</span>
      </RouterLink>
      <div class="preferences"><Preferences /></div>
      <button v-if="session.mode === 'protected'" type="button" class="ghost" :disabled="session.busy" @click="leave">{{ t('退出','Sign out') }}</button>
      <span v-else class="open-label">{{ t('开放模式','Open mode') }}</span>
    </header>
    <aside class="rail"><Navigation /></aside>
    <Overlay :open="menu" :title="t('导航','Navigation')" @close="menu = false">
      <Navigation @navigate="menu = false" />
    </Overlay>
    <main id="content" ref="main" tabindex="-1">
      <nav v-if="route.params.id" class="breadcrumb" :aria-label="t('页面位置','Breadcrumb')">
        <RouterLink :to="listLocation(section)">{{ title }}</RouterLink><span aria-hidden="true">/</span><span aria-current="page">{{ detail }}</span>
      </nav>
      <Notice v-if="failedPage" tone="error" @retry="router.push(failedPage)">{{ t('页面未能载入，请检查连接后重试。','Could not load this page. Check your connection and retry.') }}</Notice>
      <RouterView v-slot="{ Component }"><component :is="Component" :key="route.path" /></RouterView>
    </main>
  </div>
  <AuthGate />
</template>
