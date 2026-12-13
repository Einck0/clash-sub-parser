<script setup lang="ts">
import { computed, onMounted, onUnmounted, provide, ref, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import {
  ArrowDownTrayIcon, ArrowPathIcon, CheckIcon, Cog6ToothIcon, CpuChipIcon,
  DocumentDuplicateIcon, EllipsisHorizontalIcon, GlobeAltIcon, LinkIcon,
  LockClosedIcon, LockOpenIcon, MoonIcon, ServerStackIcon, ShieldCheckIcon,
  Squares2X2Icon, Square3Stack3DIcon, SunIcon,
} from '@heroicons/vue/24/outline'
import { currentLocale, t, toggleLocale, uiText } from './locales'
import { getRouteTab, isLegacyHash, isMobileMoreTab, VALID_TABS, MOBILE_PRIMARY_TABS, MOBILE_MORE_TABS, type NavTab } from './navigation'
import { applyTheme, currentTheme, initTheme, THEME_NAMES } from './theme'
import { useContentInset } from './composables/useContentInset'
import { useAuth } from './features/auth/useAuth'
import { createServiceHealth, serviceHealthKey } from './features/dashboard/serviceHealth'
import AuthGate from './features/auth/AuthGate.vue'
import Drawer from './ui/Drawer.vue'
import { drawerStack } from './ui/drawerStack'
import Popover from './ui/Popover.vue'
import ToastContainer from './ui/ToastContainer.vue'

const router = useRouter()
const route = useRoute()
const { dockRef, style: contentInset } = useContentInset()
const icons = {
  dashboard: Squares2X2Icon, subscriptions: DocumentDuplicateIcon, nodes: ServerStackIcon,
  policy: CpuChipIcon, rules: ShieldCheckIcon, dns: GlobeAltIcon, chains: LinkIcon,
  publications: ArrowDownTrayIcon, settings: Cog6ToothIcon,
}
const more = ref(false)
const main = ref<HTMLElement>()
const navigation = ref<HTMLElement>()
const themeMenu = ref<InstanceType<typeof Popover>>()
const health = createServiceHealth()
provide(serviceHealthKey, health)
const { healthStatus, healthError, refreshingHealth, checkHealth } = health
const healthLabel = computed(() => healthStatus.value === 'healthy' ? uiText('服务在线', 'Service online')
  : t(healthStatus.value === 'checking' ? 'topbar.checking' : 'topbar.connectionError'))
const { state, probe, errorMessage } = useAuth()
const allowed = computed(() => state.value === 'authenticated' || state.value === 'open')
const accessLabel = computed(() => t({
  probing: 'topbar.probing', error: 'topbar.authError', open: 'topbar.openMode',
  authenticated: 'topbar.protected', unauthenticated: 'topbar.protected',
}[state.value]))
const title = computed(() => allowed.value && route.name ? t(`nav.${String(route.name)}`) : accessLabel.value)

function navigate(event: MouseEvent, tab: NavTab) {
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  more.value = false
  // Do not reset filters or an editor when reselecting the current workspace.
  if (route.name !== tab) void router.push({ name: tab })
}

function revealTab() {
  const rail = navigation.value
  const active = rail?.querySelector<HTMLElement>('[aria-current="page"]')
  if (!rail || !active) return
  if (active.offsetLeft < rail.scrollLeft) rail.scrollLeft = active.offsetLeft
  else if (active.offsetLeft + active.offsetWidth > rail.scrollLeft + rail.clientWidth) {
    rail.scrollLeft = active.offsetLeft + active.offsetWidth - rail.clientWidth
  }
}

function resize() {
  if (window.innerWidth >= 768) more.value = false
  revealTab()
}

function syncHash() {
  // Vue Router owns canonical hashes, including in-flight navigation and guards.
  if (!isLegacyHash(location.hash)) return
  const tab = getRouteTab(location.hash)
  if (tab !== route.name) void router.replace({ name: tab })
}

function reconnect() {
  void probe()
  void checkHealth()
}

watch([() => route.fullPath, allowed], () => {
  more.value = false
  themeMenu.value?.close(false)
})
watch([title, navigation], () => {
  document.title = `${title.value} · CSP`
  revealTab()
}, { flush: 'post', immediate: true })
watch(() => route.name, (_, previous) => {
  if (!previous || !allowed.value) return
  document.documentElement.scrollTop = 0
  main.value?.focus({ preventScroll: true })
}, { flush: 'post' })

initTheme()
// Start locked, even on remount with an earlier session still in memory.
reconnect()
onMounted(() => {
  window.addEventListener('resize', resize)
  window.addEventListener('hashchange', syncHash)
  window.addEventListener('csp:auth-success', reconnect)
  syncHash()
})
onUnmounted(() => {
  window.removeEventListener('resize', resize)
  window.removeEventListener('hashchange', syncHash)
  window.removeEventListener('csp:auth-success', reconnect)
})
</script>

<template>
  <div class="csp-app min-h-dvh">
    <a href="#main-content" class="csp-skip-link" :inert="drawerStack.length > 0" @click.prevent="main?.focus()">
      {{ uiText('跳到主要内容', 'Skip to main content') }}
    </a>
    <header class="csp-topbar sticky top-0 z-20 overflow-visible" :inert="drawerStack.length > 0">
      <div class="csp-frame flex items-center justify-between gap-2 min-h-14">
        <div data-testid="workspace-brand" class="flex min-w-0 items-center gap-2">
          <Square3Stack3DIcon class="size-6 shrink-0 text-primary" />
          <strong class="text-lg font-semibold">CSP</strong>
          <span class="hidden md:inline text-[13px] text-[var(--csp-text-muted)] truncate">{{ uiText('订阅管理工作台', 'Subscription workspace') }}</span>
        </div>
        <div class="flex shrink-0 items-center gap-1 sm:gap-2" data-testid="console-tools">
          <a v-if="allowed" href="#/settings" class="console-tool" data-testid="header-auth-badge"
             :aria-label="`${accessLabel} · ${t('nav.settings')}`" :title="`${accessLabel} · ${t('nav.settings')}`"
             @click="navigate($event, 'settings')">
            <LockOpenIcon v-if="state === 'open'" class="size-[18px] text-warning" />
            <LockClosedIcon v-else class="size-[18px] text-success" />
            <span class="hidden sm:inline">{{ accessLabel }}</span>
          </a>
          <span v-else class="text-xs" data-testid="header-auth-badge">{{ accessLabel }}</span>
          <div class="header-health-indicator">
            <button type="button" class="console-tool" :title="healthError || t('topbar.refreshHealth')"
                    :aria-label="t('topbar.refreshHealth')" aria-describedby="service-status" :disabled="refreshingHealth"
                    :aria-busy="refreshingHealth" @click="checkHealth">
              <span class="size-2 rounded-full" :class="healthStatus === 'healthy' ? 'bg-success' : healthStatus === 'unhealthy' ? 'bg-error' : 'bg-warning'" />
              <span id="service-status" class="sr-only sm:not-sr-only" aria-live="polite">{{ healthLabel }}</span>
              <ArrowPathIcon class="size-4" :class="{ 'animate-spin': refreshingHealth }" />
            </button>
          </div>
          <button type="button" class="console-tool" data-testid="language-toggle" :title="t('topbar.switchLang')"
                  :aria-label="t('topbar.switchLang')" @click="toggleLocale">{{ currentLocale === 'zh-CN' ? 'EN' : '中文' }}</button>
          <Popover ref="themeMenu" panel-class="w-48" :label="t('themes.label')">
            <template #trigger="{ open, panelId }">
              <button type="button" class="console-tool" data-testid="theme-toggle" aria-haspopup="menu"
                      :aria-controls="open ? panelId : undefined" :aria-expanded="open"
                      :title="uiText('切换主题', 'Choose theme')" :aria-label="uiText('切换主题', 'Choose theme')">
                <SunIcon v-if="currentTheme === 'light'" class="size-5" />
                <MoonIcon v-else class="size-5" />
              </button>
            </template>
            <template #default="{ close }">
              <ul role="none" class="grid grid-cols-1">
                <li v-for="theme in THEME_NAMES" :key="theme" role="none">
                  <button type="button" role="menuitemradio" :aria-checked="currentTheme === theme" tabindex="-1"
                          class="flex w-full items-center gap-3 px-3 py-2.5 rounded-md hover:bg-base-200"
                          @click="applyTheme(theme); close()">
                    <span :data-theme="theme" class="size-4 rounded-full border-4 border-base-100 bg-primary ring-1 ring-current/15" />
                    {{ t(`themes.${theme}`) }}
                    <CheckIcon v-if="currentTheme === theme" class="ml-auto size-4 text-primary" />
                  </button>
                </li>
              </ul>
            </template>
          </Popover>
        </div>
      </div>
      <div v-if="allowed" class="csp-frame hidden md:block">
        <nav ref="navigation" class="desktop-navigation relative flex overflow-x-auto" data-testid="desktop-navigation"
             :aria-label="uiText('主要导航', 'Main navigation')">
          <a v-for="tab in VALID_TABS" :key="tab" :href="`#/${tab}`" :aria-label="t(`nav.${tab}`)"
             :aria-current="route.name === tab ? 'page' : undefined" @click="navigate($event, tab)">
            {{ t(`nav.${tab}`) }}
          </a>
        </nav>
      </div>
    </header>

    <main id="main-content" ref="main" tabindex="-1" :inert="drawerStack.length > 0" :aria-label="title"
          class="csp-frame csp-main pt-5 md:pt-7" :style="allowed ? contentInset : undefined">
      <RouterView v-if="allowed" />
      <div v-else class="grid place-items-center py-6 min-h-[65dvh]">
        <AuthGate v-if="state === 'unauthenticated'" />
        <section v-else-if="state === 'error'" class="csp-data-surface w-full max-w-md p-6 space-y-4" role="alert" data-testid="auth-error-alert">
          <h1 class="text-xl font-medium">{{ t('topbar.authProbeError') }}</h1>
          <p class="[overflow-wrap:anywhere]">{{ errorMessage || t('topbar.authProbeErrorDesc') }}</p>
          <button class="btn btn-primary" type="button" @click="probe"><ArrowPathIcon class="size-4" />{{ t('topbar.retryProbe') }}</button>
        </section>
        <div v-else role="status" class="flex items-center gap-2" data-testid="auth-probing-skeleton">
          <span class="loading loading-sm" />{{ uiText('正在检查访问状态', 'Checking access') }}
        </div>
      </div>
    </main>
    <ToastContainer v-if="allowed" />
    <nav v-if="allowed" ref="dockRef" class="csp-mobile-dock md:hidden fixed bottom-0 inset-x-0 z-20"
         data-testid="mobile-dock" :inert="drawerStack.length > 0" :aria-label="uiText('移动导航', 'Mobile navigation')">
      <div class="grid grid-cols-4 gap-1 max-w-lg mx-auto">
        <a v-for="tab in MOBILE_PRIMARY_TABS" :key="tab" :href="`#/${tab}`" class="dock-target touch-manipulation"
           :aria-label="t(`nav.${tab}`)" :aria-current="route.name === tab ? 'page' : undefined"
           :data-testid="`dock-link-${tab}`" @click="navigate($event, tab)">
          <component :is="icons[tab]" class="size-5" />
          {{ tab === 'subscriptions' ? uiText('订阅源', 'Sources') : tab === 'policy' ? uiText('策略组', 'Policies') : t('nav.nodes') }}
        </a>
        <button type="button" data-testid="dock-link-more" class="dock-target touch-manipulation" :aria-expanded="more"
                aria-haspopup="dialog" :aria-label="uiText('更多页面', 'More pages')" :class="{ selected: isMobileMoreTab(String(route.name)) }"
                @click="more = true">
          <EllipsisHorizontalIcon class="size-5" />{{ uiText('更多', 'More') }}
        </button>
      </div>
    </nav>
    <Drawer v-model="more" :title="uiText('更多页面', 'More pages')" width-class="md:max-w-md">
      <nav data-testid="mobile-more-sheet" :aria-label="uiText('更多页面', 'More pages')">
        <a v-for="tab in MOBILE_MORE_TABS" :key="tab" :href="`#/${tab}`" :data-testid="`dock-link-${tab}`"
           class="csp-ledger-row flex items-center gap-3 py-3.5 px-2 aria-[current=page]:text-primary"
           :aria-current="route.name === tab ? 'page' : undefined" @click="navigate($event, tab)">
          <component :is="icons[tab]" class="size-5 shrink-0" />{{ t(`nav.${tab}`) }}
          <CheckIcon v-if="route.name === tab" class="ml-auto size-4" />
        </a>
      </nav>
    </Drawer>
  </div>
</template>

<style scoped>
.console-tool, .dock-target {
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: 2.5rem;
  min-height: 2.5rem;
  gap: .375rem;
  padding: .375rem;
  border-radius: var(--csp-radius);
  font-size: .8125rem;
  font-weight: 500;
}
.console-tool:hover, .dock-target:hover { background: var(--csp-surface-hover); }
@media (min-width: 640px) {
  .header-health-indicator button { min-width: 10rem; }
}
.desktop-navigation { scrollbar-width: thin; }
.desktop-navigation a {
  flex: none;
  padding: .75rem clamp(.625rem, 1.25vw, 1.25rem);
  font-weight: 500;
  color: var(--csp-text-muted);
  outline-offset: -3px;
  white-space: nowrap;
}
.desktop-navigation a:hover { color: var(--color-base-content); }
.desktop-navigation a[aria-current] { color: var(--color-primary); box-shadow: inset 0 -2px; }
.dock-target { flex-direction: column; gap: .25rem; line-height: 1.25; font-size: .75rem; min-height: 3.25rem; }
.dock-target[aria-current], .dock-target.selected, .dock-target[aria-expanded=true] {
  color: var(--color-primary);
  background: var(--csp-surface-active);
}
</style>
