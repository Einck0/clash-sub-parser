<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted, type Component } from 'vue'
import { useRoute, useRouter, RouterView, RouterLink } from 'vue-router'
import {
  Squares2X2Icon,
  DocumentDuplicateIcon,
  ServerStackIcon,
  GlobeAltIcon,
  CpuChipIcon,
  ShieldCheckIcon,
  ArrowDownTrayIcon,
  Cog6ToothIcon,
  LinkIcon,
  SunIcon,
  MoonIcon,
  ArrowPathIcon,
  ChevronDoubleLeftIcon,
  ChevronDoubleRightIcon,
  EllipsisHorizontalIcon,
} from '@heroicons/vue/24/outline'
import { api, ApiError } from './api/client'
import { applyTheme, currentTheme, getStoredTheme, THEME_NAMES, type ThemeName } from './theme'
import ToastContainer from './ui/ToastContainer.vue'
import { useAuth } from './features/auth/useAuth'
import AuthGate from './features/auth/AuthGate.vue'
import { useContentInset } from './composables/useContentInset'
import Drawer from './ui/Drawer.vue'
import Popover from './ui/Popover.vue'
import { drawerStack } from './ui/drawerStack'
import {
  getRouteTab,
  isMobileMoreTab,
  isLegacyHash,
  type NavTab,
} from './navigation'
import { currentLocale, toggleLocale, t } from './locales'
import { uiText } from './locales/redesign'
import { displayText } from './utils/displayNames'
import { router as fallbackRouter } from './router'

const injectedRouter = useRouter()
const injectedRoute = useRoute()
const router = injectedRouter || fallbackRouter

const { dockRef, style: contentInsetStyle } = useContentInset(52)

const themes = THEME_NAMES

const isCollapsed = ref<boolean>(false)
if (typeof window !== 'undefined') {
  try {
    isCollapsed.value = localStorage.getItem('csp_sidebar_collapsed') === 'true'
  } catch {
    // ignore
  }
}

function toggleCollapse() {
  isCollapsed.value = !isCollapsed.value
  try {
    localStorage.setItem('csp_sidebar_collapsed', String(isCollapsed.value))
  } catch {
    // ignore
  }
}

interface NavItemDef {
  id: NavTab
  path: string
  labelKey: string
  defaultLabel: string
  icon: Component
}

function navItemLabel(item: NavItemDef): string {
  const translated = t(item.labelKey)
  return translated !== item.labelKey ? translated : item.defaultLabel
}

// Navigation follows the operator's sequence: inventory, routing, delivery.
const navGroups: Array<{
  id: string
  titleZh: string
  titleEn: string
  items: NavItemDef[]
}> = [
  {
    id: 'core',
    titleZh: '库存',
    titleEn: 'Inventory',
    items: [
      { id: 'dashboard', path: '/dashboard', labelKey: 'nav.dashboard', defaultLabel: 'Overview', icon: Squares2X2Icon },
      { id: 'subscriptions', path: '/subscriptions', labelKey: 'nav.subscriptions', defaultLabel: 'Subscriptions', icon: DocumentDuplicateIcon },
      { id: 'nodes', path: '/nodes', labelKey: 'nav.nodes', defaultLabel: 'Nodes', icon: ServerStackIcon },
    ],
  },
  {
    id: 'rules-dns',
    titleZh: '路由',
    titleEn: 'Routing',
    items: [
      { id: 'policy', path: '/policy', labelKey: 'nav.policy', defaultLabel: 'Policy groups', icon: CpuChipIcon },
      { id: 'rules', path: '/rules', labelKey: 'nav.rules', defaultLabel: 'Routing rules', icon: ShieldCheckIcon },
      { id: 'dns', path: '/dns', labelKey: 'nav.dns', defaultLabel: 'DNS', icon: GlobeAltIcon },
      { id: 'chains', path: '/chains', labelKey: 'nav.chains', defaultLabel: 'Proxy Chains', icon: LinkIcon },
    ],
  },
  {
    id: 'system',
    titleZh: '交付与管理',
    titleEn: 'Delivery & administration',
    items: [
      { id: 'publications', path: '/publications', labelKey: 'nav.publications', defaultLabel: 'Exports', icon: ArrowDownTrayIcon },
      { id: 'settings', path: '/settings', labelKey: 'nav.settings', defaultLabel: 'Settings', icon: Cog6ToothIcon },
    ],
  },
]

// Flattened list for lookup
const allNavItems: NavItemDef[] = navGroups.flatMap((g) => g.items)

// Mobile primary items: Nodes, Policy, Subscriptions
const mobilePrimaryItems: NavItemDef[] = [
  allNavItems.find((i) => i.id === 'nodes')!,
  allNavItems.find((i) => i.id === 'policy')!,
  allNavItems.find((i) => i.id === 'subscriptions')!,
]

// Mobile more items: Dashboard, DNS, Chains, Rules, Publications, Settings
const mobileMoreItems: NavItemDef[] = [
  allNavItems.find((i) => i.id === 'dashboard')!,
  allNavItems.find((i) => i.id === 'dns')!,
  allNavItems.find((i) => i.id === 'chains')!,
  allNavItems.find((i) => i.id === 'rules')!,
  allNavItems.find((i) => i.id === 'publications')!,
  allNavItems.find((i) => i.id === 'settings')!,
]

const currentActiveId = computed<string>(() => {
  return String(injectedRoute?.name || getRouteTab() || 'dashboard')
})

const isMoreActive = computed<boolean>(() => {
  return isMobileMoreTab(currentActiveId.value)
})

const isMoreOpen = ref<boolean>(false)

function toggleMore() {
  isMoreOpen.value = !isMoreOpen.value
}

function closeMore() {
  isMoreOpen.value = false
}

const currentTitle = computed(() => {
  const rName = currentActiveId.value
  const matched = allNavItems.find((item) => item.id === rName)
  if (matched) {
    return navItemLabel(matched)
  }
  return rName.replace('-', ' ')
})

function themeLabel(theme: ThemeName): string {
  switch (theme) {
    case 'light':
      return t('themes.light')
    case 'dark':
      return t('themes.dark')
    case 'dim':
      return t('themes.dim')
    case 'cyberpunk':
      return t('themes.cyberpunk')
    case 'cupcake':
      return t('themes.cupcake')
    case 'dracula':
      return t('themes.dracula')
    case 'nord':
      return t('themes.nord')
    default:
      return theme
  }
}

const isItemActive = (item: NavItemDef) => {
  if (injectedRoute && injectedRoute.name) {
    return injectedRoute.name === item.id || injectedRoute.path === item.path
  }
  return currentActiveId.value === item.id
}

const healthStatus = ref<'checking' | 'healthy' | 'unhealthy'>('checking')
const refreshingHealth = ref(false)
const healthDetails = ref<string>('Connecting to control plane...')
const requestId = ref<string>('')

const {
  state: authState,
  status: authStatus,
  errorMessage: authErrorMessage,
  probe: probeAuth,
} = useAuth()

const viewKey = ref(0)

const themePopover = ref<InstanceType<typeof Popover> | null>(null)

function focusMain() {
  document.getElementById('main-content')?.focus()
}

function handleViewportResize() {
  if (window.innerWidth >= 768) closeMore()
}

watch(() => injectedRoute?.fullPath, () => {
  closeMore()
  themePopover.value?.close(false)
})

const switchTheme = (theme: ThemeName) => {
  applyTheme(theme)
}

let healthRequest = 0
const checkHealth = async () => {
  const request = ++healthRequest
  refreshingHealth.value = true
  requestId.value = ''
  try {
    const res = await api.get<{ status: string }>('/healthz')
    if (request !== healthRequest) return
    healthStatus.value = 'healthy'
    healthDetails.value = displayText(res.status)
  } catch (err) {
    if (request !== healthRequest) return
    healthStatus.value = 'unhealthy'
    if (err instanceof ApiError) {
      healthDetails.value = displayText(`${err.code}: ${err.message}`)
      requestId.value = err.requestId || ''
    } else {
      healthDetails.value = displayText(String(err))
    }
  } finally {
    if (request === healthRequest) refreshingHealth.value = false
  }
}

function handleNavigation(tabId: NavTab, path: string, event?: MouseEvent) {
  if (event && (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)) return
  event?.preventDefault()
  closeMore()
  if (router.currentRoute.value.name === tabId) return
  return router.push(path).catch(() => {})
}

const handleHashChange = () => {
  if (typeof window === 'undefined') return
  const rawHash = window.location.hash || ''
  // Only normalize non-canonical legacy hashes (e.g. #nodes, #subscriptions without leading slash).
  // Canonical hashes (#/nodes, #/settings) and empty hashes are governed exclusively by VueRouter.
  if (isLegacyHash(rawHash)) {
    const targetTab = getRouteTab(rawHash)
    if (targetTab && router?.currentRoute?.value?.name !== targetTab) {
      router.replace({ name: targetTab }).catch(() => {})
    }
  }
}

const handleAuthSuccess = () => {
  viewKey.value++
  probeAuth()
  checkHealth()
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('resize', handleViewportResize)
    window.addEventListener('hashchange', handleHashChange)
    window.addEventListener('csp:auth-success', handleAuthSuccess)
    // If mounted with a legacy non-canonical hash (e.g. #nodes), normalize it once
    handleHashChange()
  }
  switchTheme(getStoredTheme())
  checkHealth()
  probeAuth()
})

onUnmounted(() => {
  healthRequest++
  if (typeof window !== 'undefined') {
    window.removeEventListener('resize', handleViewportResize)
    window.removeEventListener('hashchange', handleHashChange)
    window.removeEventListener('csp:auth-success', handleAuthSuccess)
  }
})
</script>

<template>
  <div class="csp-app min-h-screen bg-base-100 flex flex-col md:flex-row text-base-content">
    <a href="#main-content" class="csp-skip-link" @click.prevent="focusMain">{{ uiText('跳到主要内容', 'Skip to main content') }}</a>
    <!-- Desktop Collapsible Grouped Sidebar -->
    <aside
      :inert="drawerStack.length > 0"
      class="csp-sidebar hidden md:flex flex-col border-r select-none shrink-0 sticky top-0 h-dvh overflow-y-auto z-20"
      :class="isCollapsed ? 'w-14' : 'w-52'"
    >
      <!-- Sidebar Header / Logo -->
      <div class="h-12 flex items-center px-3 border-b border-[var(--csp-border)] shrink-0" :class="isCollapsed ? 'justify-center' : 'justify-between'">
        <div v-if="!isCollapsed" class="flex items-center gap-2.5 overflow-hidden">
          <div class="w-6 h-6 rounded-md bg-primary text-primary-content flex items-center justify-center font-semibold text-xs shrink-0">
            C
          </div>
          <div v-if="!isCollapsed" class="min-w-0 transition-opacity duration-150">
            <p class="font-semibold text-[13px] leading-tight tracking-tight truncate">CSP</p>
            <p class="text-[11px] leading-tight text-base-content/55 truncate">{{ uiText('订阅管理工作台', 'Subscription workspace') }}</p>
          </div>
        </div>

        <button
          type="button"
          @click="toggleCollapse"
          class="btn btn-ghost btn-xs btn-square text-base-content/55 hover:text-base-content shrink-0"
          :title="isCollapsed ? t('nav.expand') : t('nav.collapse')"
          :aria-label="isCollapsed ? t('nav.expand') : t('nav.collapse')"
          :aria-expanded="!isCollapsed"
          data-testid="sidebar-collapse-toggle"
        >
          <ChevronDoubleLeftIcon v-if="!isCollapsed" class="w-3.5 h-3.5" />
          <ChevronDoubleRightIcon v-else class="w-3.5 h-3.5" />
        </button>
      </div>

      <!-- Sidebar Grouped Navigation Links -->
      <nav class="flex-1 p-2 space-y-3 overflow-y-auto" :aria-label="uiText('主导航', 'Main navigation')">
        <div v-for="group in navGroups" :key="group.id" class="space-y-0.5">
          <div
            v-if="!isCollapsed"
            class="px-2.5 pt-1.5 pb-0.5 text-[10.5px] font-medium uppercase tracking-[0.05em] text-base-content/50 truncate select-none"
          >
            {{ uiText(group.titleZh, group.titleEn) }}
          </div>
          <div v-else class="h-px bg-[var(--csp-border)] my-1.5 mx-1.5" />

          <RouterLink
            v-for="item in group.items"
            :key="item.id"
            :to="item.path"
            custom
            v-slot="{ href, isActive }"
          >
            <a
              :href="href"
              :aria-label="navItemLabel(item)"
              :aria-current="(isActive || isItemActive(item)) ? 'page' : undefined"
              @click="handleNavigation(item.id, item.path, $event)"
              class="csp-nav-link w-full flex items-center gap-2.5 rounded-md text-[13px] font-medium transition-colors cursor-pointer"
              :class="[
                isActive || isItemActive(item)
                  ? 'text-base-content font-semibold'
                  : 'hover:bg-[var(--csp-surface-hover)] text-base-content/75 hover:text-base-content',
                isCollapsed ? 'justify-center px-1.5 py-1.5' : 'px-2.5 py-1.5',
              ]"
              :title="isCollapsed ? navItemLabel(item) : undefined"
            >
              <component :is="item.icon" class="w-4 h-4 shrink-0" />
              <span v-if="!isCollapsed" class="truncate">{{ navItemLabel(item) }}</span>
            </a>
          </RouterLink>
        </div>
      </nav>

      <!-- Desktop Sidebar Footer (Themes) -->
      <div class="px-2.5 py-2 border-t border-[var(--csp-border)] shrink-0">
        <div v-if="!isCollapsed" class="flex items-center justify-between text-[11px] text-base-content/60">
          <span class="truncate">{{ t('themes.label') }}：{{ themeLabel(currentTheme) }}</span>
          <div class="flex gap-0.5">
            <button
              v-for="tName in themes.slice(0, 3)"
              :key="tName"
              @click="switchTheme(tName)"
              class="btn btn-xs btn-ghost px-1.5 min-h-6 h-6 text-[11px]"
              :class="{ 'bg-[var(--csp-surface)] text-base-content border border-[var(--csp-border-strong)]': currentTheme === tName }"
              :title="themeLabel(tName)"
              :aria-label="themeLabel(tName)"
              :aria-pressed="currentTheme === tName"
            >
              {{ tName === 'light' ? 'L' : tName === 'dark' ? 'D' : 'M' }}
            </button>
          </div>
        </div>
        <div v-else class="flex justify-center">
          <button
            @click="switchTheme(currentTheme === 'dark' ? 'light' : 'dark')"
            class="btn btn-ghost btn-xs btn-square"
            :title="`${t('themes.label')}：${themeLabel(currentTheme)}`"
            :aria-label="uiText('切换明暗主题', 'Switch light and dark theme')"
          >
            <SunIcon v-if="currentTheme === 'light'" class="w-3.5 h-3.5" />
            <MoonIcon v-else class="w-3.5 h-3.5" />
          </button>
        </div>
      </div>
    </aside>

    <!-- Main Content Container -->
    <div class="flex-1 flex flex-col min-w-0 overflow-x-clip">
      <!-- Topbar Header -->
      <header :inert="drawerStack.length > 0" class="csp-topbar h-12 border-b flex items-center justify-between px-3 sm:px-5 sticky top-0 z-20 backdrop-blur-md w-full overflow-visible">
        <div class="flex items-center gap-2 sm:gap-2.5 min-w-0 shrink">
          <RouterLink
            to="/dashboard"
            class="md:hidden w-7 h-7 rounded-md bg-primary text-primary-content flex items-center justify-center font-semibold text-xs shrink-0"
            :aria-label="t('nav.dashboard')"
          >
            C
          </RouterLink>
          <!-- Single visible title level -->
          <span class="font-medium text-sm capitalize truncate">{{ currentTitle }}</span>
        </div>

        <div class="flex items-center gap-1.5 sm:gap-2 shrink-0">
          <!-- Auth Badge -->
          <RouterLink to="/settings" custom v-slot="{ href }">
            <a
              :href="href"
              data-testid="header-auth-badge"
              :aria-label="uiText('查看访问保护设置', 'View access protection settings')"
              class="flex items-center gap-1.5 px-1.5 sm:px-2.5 py-0.5 rounded-full text-[11.5px] font-medium border transition-colors cursor-pointer header-auth-badge shrink-0 touch-manipulation select-none"
              :class="{
                'bg-warning/10 text-warning border-warning/25 hover:bg-warning/15': authState === 'open',
                'bg-success/10 text-success border-success/25 hover:bg-success/15': authState === 'authenticated',
                'bg-error/10 text-error border-error/25 hover:bg-error/15': authState === 'unauthenticated',
                'bg-[var(--csp-surface-muted)] text-base-content/60 border-[var(--csp-border)]': authState === 'probing',
                'bg-error/10 text-error border-error/25': authState === 'error',
              }"
              :title="authState === 'open' ? t('topbar.openModeTooltip') : authState === 'authenticated' ? t('topbar.protectedAuthTooltip') : authState === 'unauthenticated' ? t('topbar.protectedUnauthTooltip') : t('topbar.probingTooltip')"
              @click="handleNavigation('settings', '/settings', $event)"
            >
              <span
                class="w-1.5 h-1.5 rounded-full inline-block shrink-0"
                :class="{
                  'bg-warning': authState === 'open',
                  'bg-success': authState === 'authenticated',
                  'bg-error': authState === 'unauthenticated' || authState === 'error',
                  'bg-base-content/40 animate-pulse': authState === 'probing',
                }"
              />
              <span class="hidden sm:inline whitespace-nowrap">{{ authState === 'open' ? t('topbar.openMode') : (authState === 'authenticated' || authState === 'unauthenticated') ? t('topbar.protected') : authState === 'probing' ? t('topbar.probing') : t('topbar.authError') }}</span>
            </a>
          </RouterLink>

          <!-- Live Health Indicator -->
          <div :title="healthStatus === 'unhealthy' ? healthDetails : uiText('服务响应状态，不代表节点或配置已验证', 'Service response, not node or configuration validation')" class="flex items-center gap-1.5 px-1.5 sm:px-2.5 py-0.5 rounded-full text-[11.5px] font-medium border border-[var(--csp-border)] bg-[var(--csp-surface)] header-health-indicator shrink-0 select-none">
            <span
              class="w-1.5 h-1.5 rounded-full shrink-0"
              :class="{
                'bg-warning animate-pulse': healthStatus === 'checking',
                'bg-success': healthStatus === 'healthy',
                'bg-error': healthStatus === 'unhealthy'
              }"
            />
            <span class="hidden sm:inline-grid csp-header-status capitalize whitespace-nowrap"><span aria-hidden="true">{{ uiText('服务在线', 'Service online') }}</span><span aria-hidden="true">{{ t('topbar.connectionError') }}</span><span aria-hidden="true">{{ t('topbar.checking') }}</span><span>{{ healthStatus === 'healthy' ? uiText('服务在线', 'Service online') : healthStatus === 'unhealthy' ? t('topbar.connectionError') : t('topbar.checking') }}</span></span>
            <button type="button" :disabled="refreshingHealth" :aria-busy="refreshingHealth" @click="checkHealth" class="btn btn-ghost btn-xs btn-circle min-h-5 h-5 w-5 touch-manipulation" :title="t('topbar.refreshHealth')" :aria-label="t('topbar.refreshHealth')">
              <ArrowPathIcon class="w-3 h-3" :class="{ 'animate-spin': refreshingHealth }" />
            </button>
          </div>

          <!-- Language Toggle Button -->
          <button
            type="button"
            class="btn btn-ghost btn-xs px-2 font-mono text-[11px] touch-manipulation select-none"
            :title="t('topbar.switchLang')"
            :aria-label="t('topbar.switchLang')"
            data-testid="language-toggle"
            @click="toggleLocale"
          >
            {{ currentLocale === 'zh-CN' ? '中 / EN' : 'EN / 中' }}
          </button>

          <Popover ref="themePopover" class="shrink-0" panel-class="w-44" :label="t('themes.label')">
            <template #trigger="{ open, panelId }">
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square touch-manipulation"
                :aria-label="uiText('切换主题', 'Choose theme')"
                data-testid="theme-toggle"
                aria-haspopup="menu"
                :aria-controls="open ? panelId : undefined"
                :aria-expanded="open"
              >
                <SunIcon v-if="currentTheme === 'light'" class="w-4 h-4" />
                <MoonIcon v-else class="w-4 h-4" />
              </button>
            </template>
            <template #default="{ close }">
              <ul class="menu menu-xs grid grid-cols-1 w-full p-0" role="none">
                <li v-for="tName in themes" :key="tName" role="none">
                  <button
                    type="button"
                    role="menuitemradio"
                    :aria-checked="currentTheme === tName"
                    tabindex="-1"
                    @click="switchTheme(tName); close()"
                    class="capitalize touch-manipulation w-full text-left"
                    :class="{ 'menu-active': currentTheme === tName }"
                  >
                    {{ themeLabel(tName) }}
                  </button>
                </li>
              </ul>
            </template>
          </Popover>
        </div>
      </header>

      <!-- Main Body: routed content scroll container with dynamic clearance -->
      <main
        :inert="drawerStack.length > 0"
        id="main-content"
        tabindex="-1"
        :aria-label="currentTitle"
        class="csp-main flex-1 px-3 py-3 sm:px-5 sm:py-4 lg:px-6 max-w-[96rem] w-full mx-auto space-y-3.5 overflow-x-clip"
        :style="contentInsetStyle"
      >
        <h1 class="sr-only">{{ currentTitle }}</h1>
        <!-- 1. Probing Skeleton -->
        <div v-if="authState === 'probing'" role="status" :aria-label="uiText('正在检查访问状态', 'Checking access')" class="space-y-4 animate-pulse p-4" data-testid="auth-probing-skeleton">
          <div class="h-8 bg-base-300 rounded w-1/4"></div>
          <div class="h-32 bg-base-300 rounded"></div>
          <div class="h-64 bg-base-300 rounded"></div>
        </div>

        <!-- 2. Probing Error -->
        <div v-else-if="authState === 'error'" role="alert" class="alert alert-error shadow-lg flex flex-wrap [overflow-wrap:anywhere]" data-testid="auth-error-alert">
          <div>
            <h3 class="font-bold">{{ t('topbar.authProbeError') }}</h3>
            <div class="text-xs">{{ authErrorMessage || t('topbar.authProbeErrorDesc') }}</div>
          </div>
          <div class="flex-none">
            <button class="btn btn-sm btn-outline" @click="probeAuth">{{ t('topbar.retryProbe') }}</button>
          </div>
        </div>

        <!-- 3. Unauthenticated: AuthGate -->
        <AuthGate v-else-if="authState === 'unauthenticated'" />

        <!-- 4. Open or Authenticated: Business views via RouterView -->
        <template v-else>
          <RouterView :key="viewKey" />
        </template>
      </main>

      <ToastContainer />

      <!-- Mobile Bottom Navigation: 4 items (Nodes, Policy, Subscriptions, More) -->
      <nav
        :inert="drawerStack.length > 0"
        ref="dockRef"
        data-testid="mobile-dock"
        class="csp-mobile-dock md:hidden fixed bottom-3 sm:bottom-4 inset-x-3 sm:inset-x-6 mx-auto max-w-md py-2 px-2 backdrop-blur-xl border rounded-2xl z-20 pb-[calc(0.5rem+env(safe-area-inset-bottom,0px))] touch-manipulation select-none"
        :aria-label="uiText('移动导航', 'Mobile navigation')"
      >
        <!-- Single 4-column row -->
        <div class="grid grid-cols-4 gap-1 w-full">
          <!-- 1. Node Ledger -->
          <RouterLink
            v-for="item in mobilePrimaryItems"
            :key="item.id"
            :to="item.path"
            custom
            v-slot="{ href, isActive }"
          >
            <a
              :href="href"
              :aria-current="(isActive || isItemActive(item)) ? 'page' : undefined"
              :data-testid="`dock-link-${item.id}`"
              @click="handleNavigation(item.id, item.path, $event)"
              class="flex flex-col items-center justify-center py-1.5 px-1 rounded-xl text-[11px] font-medium transition-colors touch-manipulation select-none cursor-pointer"
              :class="isActive || isItemActive(item) ? 'bg-primary/14 text-primary font-semibold' : 'text-base-content/70 hover:text-base-content hover:bg-[var(--csp-surface-muted)]'"
            >
              <component :is="item.icon" class="w-4 h-4 mb-0.5 shrink-0" />
              <span class="truncate max-w-full leading-tight text-center">{{ navItemLabel(item) }}</span>
            </a>
          </RouterLink>

          <!-- 4. More Button -->
          <button
            type="button"
            data-testid="dock-link-more"
            @click="toggleMore"
            class="flex flex-col items-center justify-center py-1.5 px-1 rounded-xl text-[11px] font-medium transition-colors touch-manipulation select-none cursor-pointer"
            :class="isMoreActive || isMoreOpen ? 'bg-primary/14 text-primary font-semibold' : 'text-base-content/70 hover:text-base-content hover:bg-[var(--csp-surface-muted)]'"
            :aria-expanded="isMoreOpen ? 'true' : 'false'"
            :aria-label="uiText('更多页面', 'More pages')"
            aria-haspopup="dialog"
          >
            <EllipsisHorizontalIcon class="w-4 h-4 mb-0.5 shrink-0" />
            <span class="truncate max-w-full leading-tight text-center">{{ uiText('更多', 'More') }}</span>
          </button>
        </div>

        <Drawer v-model="isMoreOpen" :title="uiText('更多页面', 'More pages')" width-class="md:max-w-md">
          <div data-testid="mobile-more-sheet" class="grid grid-cols-2 gap-2.5">
            <RouterLink v-for="item in mobileMoreItems" :key="item.id" :to="item.path" custom v-slot="{ href, isActive }">
              <a :href="href" :aria-current="(isActive || isItemActive(item)) ? 'page' : undefined"
                :data-testid="`dock-link-${item.id}`" @click="handleNavigation(item.id, item.path, $event)"
                class="flex items-center gap-2.5 p-2.5 rounded-lg border text-[13px] font-medium transition-colors"
                :class="isActive || isItemActive(item) ? 'bg-primary/12 border-primary/30 text-primary' : 'bg-[var(--csp-surface-muted)] border-[var(--csp-border)] hover:bg-[var(--csp-surface-hover)]'">
                <component :is="item.icon" class="w-4 h-4 shrink-0" />
                <span class="break-words min-w-0">{{ navItemLabel(item) }}</span>
              </a>
            </RouterLink>
          </div>
        </Drawer>
      </nav>
    </div>
  </div>
</template>
