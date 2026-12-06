<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { EllipsisHorizontalIcon, ArrowRightOnRectangleIcon } from '@heroicons/vue/24/outline'
import { workspaces, navigationGroups, mobilePrimary } from './navigation'
import { useServices } from '../shared/services'
import UiDialog from '../shared/ui/UiDialog.vue'
import PreferenceControls from '../shared/ui/PreferenceControls.vue'
import { useAppearance } from '../shared/ui/appearance'
const { t } = useI18n()
const { session } = useServices()
const { navigation } = useAppearance()
const route = useRoute()
const moreOpen = ref(false)
const main = ref<HTMLElement>()
const primary = computed(() => mobilePrimary.map(id => workspaces.find(item => item.id === id)!))
const secondaryActive = computed(() => !mobilePrimary.some(id => route.meta.workspace === id))
const target = (item: typeof workspaces[number]) => route.meta.workspace === item.id ? route.fullPath : item.path
const isActive = (id: string) => route.meta.workspace === id
const focusMain = () => main.value?.focus({ preventScroll: true })
watch(() => route.path, async () => { moreOpen.value = false; await nextTick(); focusMain() })
watchEffect(() => { document.title = `${t(String(route.meta.titleKey || 'app.workspace'))} · CSP` })
let desktopMedia: MediaQueryList | undefined
const closeOnDesktop = () => { if (desktopMedia?.matches) moreOpen.value = false }
function restoreFocus(event: Event) {
  if (desktopMedia?.matches) { event.preventDefault(); focusMain() }
}
onMounted(() => {
  desktopMedia = window.matchMedia?.('(min-width: 768px)')
  desktopMedia?.addEventListener('change', closeOnDesktop)
})
onScopeDispose(() => desktopMedia?.removeEventListener('change', closeOnDesktop))
</script>
<template>
  <a class="skip-link" href="#workspace-main" @click="focusMain">{{ t('app.skip') }}</a>
  <div class="app-shell" :class="{ 'is-compact': navigation === 'compact' }">
    <aside class="sidebar">
      <RouterLink class="brand" to="/nodes" :aria-label="`${t('app.name')} · ${t('app.workspace')}`"><span class="brand-symbol" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M5 6h9a5 5 0 0 1 0 10H9M9 12l-4 4 4 4" /></svg></span><span class="brand-text">{{ t('app.name') }}<small>{{ t('app.workspace') }}</small></span></RouterLink>
      <nav :aria-label="t('app.navigation')"><div v-for="group in navigationGroups" :key="group" class="nav-group"><p class="nav-group-label">{{ t(`app.${group}`) }}</p><RouterLink v-for="item in workspaces.filter(item => item.group === group)" :key="item.id" :to="target(item)" class="nav-link" :class="{ 'is-current': isActive(item.id) }" :aria-label="t(`nav.${item.id}`)" :title="t(`nav.${item.id}`)" :aria-current="isActive(item.id) ? 'page' : undefined"><component :is="item.icon" aria-hidden="true" /><span>{{ t(`nav.${item.id}`) }}</span></RouterLink></div></nav>
    </aside>
    <div class="workspace-column">
      <header class="app-header"><span class="header-context">{{ t('app.workspace') }}</span><div class="header-actions"><span class="session-label">{{ t(session.status.value?.mode === 'open' ? 'app.openMode' : 'app.protectedMode') }}</span><RouterLink to="/settings/appearance" class="header-preferences">{{ t('settings.appearance') }}</RouterLink><button v-if="session.status.value?.mode === 'protected'" class="icon-button" :aria-label="t('app.logout')" :title="t('app.logout')" @click="session.logout()"><ArrowRightOnRectangleIcon aria-hidden="true" /></button></div></header>
      <main id="workspace-main" ref="main" class="main-content" tabindex="-1"><slot /></main>
    </div>
    <nav class="mobile-dock" :class="{ 'is-covered': moreOpen }" :aria-label="t('app.navigation')" data-testid="framework-mobile-nav">
      <RouterLink v-for="item in primary" :key="item.id" :to="target(item)" :aria-label="t(`nav.${item.id}`)" :aria-current="isActive(item.id) ? 'page' : undefined"><component :is="item.icon" aria-hidden="true" /><span>{{ t(`navShort.${item.id}`) }}</span></RouterLink>
      <UiDialog v-model:open="moreOpen" :title="t('app.allAreas')" :description="t('app.navigationHint')" @close-auto-focus="restoreFocus">
        <template #trigger><button class="more-trigger" :class="{ 'is-current': secondaryActive }" data-testid="framework-more"><EllipsisHorizontalIcon aria-hidden="true" /><span>{{ t('app.more') }}</span></button></template>
        <nav class="more-navigation" :aria-label="t('app.navigation')"><RouterLink v-for="item in workspaces" :key="item.id" :to="target(item)" :aria-current="isActive(item.id) ? 'page' : undefined" @click="moreOpen = false"><component :is="item.icon" aria-hidden="true" /><span>{{ t(`nav.${item.id}`) }}</span></RouterLink></nav>
        <PreferenceControls />
      </UiDialog>
    </nav>
  </div>
</template>
