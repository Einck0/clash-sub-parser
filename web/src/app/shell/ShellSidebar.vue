<script setup lang="ts">
import type { Component } from 'vue'
import { RouterLink } from 'vue-router'
import { ChevronDoubleLeftIcon, ChevronDoubleRightIcon, MoonIcon, SunIcon } from '@heroicons/vue/24/outline'
import type { NavTab } from '../../navigation'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import type { ThemeName } from '../../theme'

export interface ShellNavItem {
  id: NavTab
  path: string
  labelKey: string
  defaultLabel: string
  icon: Component
}

export interface ShellNavGroup {
  id: string
  titleZh: string
  titleEn: string
  items: ShellNavItem[]
}

const props = defineProps<{
  groups: ShellNavGroup[]
  collapsed: boolean
  currentTheme: ThemeName
  themes: readonly ThemeName[]
  navItemLabel: (item: ShellNavItem) => string
  isItemActive: (item: ShellNavItem) => boolean
  themeLabel: (theme: ThemeName) => string
  inert: boolean
}>()

const emit = defineEmits<{
  (event: 'toggle-collapse'): void
  (event: 'navigate', tabId: NavTab, path: string, click: MouseEvent): void
  (event: 'switch-theme', theme: ThemeName): void
}>()
</script>

<template>
  <aside
    :inert="props.inert"
    class="csp-sidebar hidden md:flex flex-col select-none shrink-0 sticky top-0 h-dvh overflow-y-auto z-20"
    :class="props.collapsed ? 'w-20' : 'w-56'"
    data-testid="desktop-sidebar"
  >
    <div class="csp-shell-brand h-16 flex items-center px-4 border-b shrink-0" :class="props.collapsed ? 'justify-center' : 'justify-between'">
      <div v-if="!props.collapsed" class="flex items-center gap-3 overflow-hidden">
        <div class="csp-brand-mark">C</div>
        <div class="min-w-0">
          <p class="font-bold text-sm tracking-wide truncate">CSP</p>
          <p class="text-xs csp-text-muted truncate">{{ uiText('订阅管理工作台', 'Subscription workspace') }}</p>
        </div>
      </div>
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-circle csp-shell-muted shrink-0"
        :title="props.collapsed ? t('nav.expand') : t('nav.collapse')"
        :aria-label="props.collapsed ? t('nav.expand') : t('nav.collapse')"
        :aria-expanded="!props.collapsed"
        data-testid="sidebar-collapse-toggle"
        @click="emit('toggle-collapse')"
      >
        <ChevronDoubleLeftIcon v-if="!props.collapsed" class="w-4 h-4" />
        <ChevronDoubleRightIcon v-else class="w-4 h-4" />
      </button>
    </div>

    <nav class="flex-1 p-3 space-y-4 overflow-y-auto" :aria-label="uiText('主导航', 'Main navigation')">
      <div v-for="group in props.groups" :key="group.id" class="space-y-1">
        <div v-if="!props.collapsed" class="px-3 pt-2 pb-1 text-[11px] font-semibold uppercase tracking-wider csp-text-muted truncate select-none">
          {{ uiText(group.titleZh, group.titleEn) }}
        </div>
        <div v-else class="h-px csp-divider my-2 mx-2" />
        <RouterLink v-for="item in group.items" :key="item.id" :to="item.path" custom v-slot="{ href, isActive }">
          <a
            :href="href"
            :aria-label="props.navItemLabel(item)"
            :aria-current="(isActive || props.isItemActive(item)) ? 'page' : undefined"
            class="csp-nav-link w-full flex items-center gap-3 rounded-lg text-sm font-medium transition-colors cursor-pointer"
            :class="[
              isActive || props.isItemActive(item) ? 'csp-nav-link-active' : 'csp-nav-link-idle',
              props.collapsed ? 'justify-center px-2 py-2.5' : 'px-3.5 py-2.5',
            ]"
            :title="props.collapsed ? props.navItemLabel(item) : undefined"
            @click="emit('navigate', item.id, item.path, $event)"
          >
            <component :is="item.icon" class="w-5 h-5 shrink-0" />
            <span v-if="!props.collapsed" class="truncate">{{ props.navItemLabel(item) }}</span>
          </a>
        </RouterLink>
      </div>
    </nav>

    <div class="p-3 border-t csp-shell-footer shrink-0">
      <div v-if="!props.collapsed" class="flex items-center justify-between text-xs csp-text-muted">
        <span>{{ t('themes.label') }}：{{ props.themeLabel(props.currentTheme) }}</span>
        <div class="flex gap-1">
          <button
            v-for="theme in props.themes.slice(0, 3)"
            :key="theme"
            type="button"
            class="btn btn-xs btn-ghost"
            :class="{ 'btn-active': props.currentTheme === theme }"
            :aria-label="props.themeLabel(theme)"
            :aria-pressed="props.currentTheme === theme"
            @click="emit('switch-theme', theme)"
          >{{ theme[0]?.toUpperCase() }}</button>
        </div>
      </div>
      <div v-else class="flex justify-center">
        <button
          type="button"
          class="btn btn-ghost btn-xs btn-circle"
          :title="`${t('themes.label')}：${props.themeLabel(props.currentTheme)}`"
          :aria-label="uiText('切换明暗主题', 'Switch light and dark theme')"
          @click="emit('switch-theme', props.currentTheme === 'dark' ? 'light' : 'dark')"
        >
          <SunIcon v-if="props.currentTheme === 'light'" class="w-4 h-4" />
          <MoonIcon v-else class="w-4 h-4" />
        </button>
      </div>
    </div>
  </aside>
</template>
