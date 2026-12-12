<script setup lang="ts">
import { CheckIcon } from '@heroicons/vue/24/outline'
import { currentLocale, setLocale, t, uiText } from '../../locales'
import { applyTheme, currentTheme, THEME_NAMES } from '../../theme'
import SettingsPanel from './SettingsPanel.vue'
</script>

<template>
  <div data-testid="appearance-settings">
    <SettingsPanel data-testid="theme-settings-card" :title="t('settings.themeTitle')"
      :description="uiText('偏好即时生效，仅限当前浏览器。', 'Preferences apply immediately in this browser.')">
      <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-2" role="group" :aria-label="t('settings.themeTitle')">
        <button v-for="theme in THEME_NAMES" :key="theme" type="button" :aria-pressed="currentTheme === theme"
          class="flex min-w-0 items-center justify-between gap-2 rounded-lg border px-3 py-3 text-[13px] [overflow-wrap:anywhere]"
          :class="currentTheme === theme ? 'border-primary bg-[var(--csp-surface-active)] font-medium' : 'border-[var(--csp-border)] hover:bg-[var(--csp-row-hover)]'"
          @click="applyTheme(theme)">
          <span :data-theme="theme" class="grid size-7 shrink-0 place-items-center rounded-md border border-base-300 bg-base-100" aria-hidden="true">
            <span class="size-3 rounded-full bg-primary" />
          </span>
          <span class="min-w-0 flex-1 text-start">{{ t(`themes.${theme}`) }}</span>
          <CheckIcon class="size-4 shrink-0 text-primary" :class="{ invisible: currentTheme !== theme }" />
        </button>
      </div>
    </SettingsPanel>
    <SettingsPanel data-testid="language-settings-card" :title="t('settings.languageTitle')">
      <div class="csp-tabs" role="group" :aria-label="t('settings.languageTitle')">
        <button type="button" lang="zh-CN" class="csp-tab" :class="{ 'csp-tab-active': currentLocale === 'zh-CN' }" :aria-pressed="currentLocale === 'zh-CN'" @click="setLocale('zh-CN')">简体中文</button>
        <button type="button" lang="en-US" class="csp-tab" :class="{ 'csp-tab-active': currentLocale === 'en-US' }" :aria-pressed="currentLocale === 'en-US'" @click="setLocale('en-US')">English</button>
      </div>
    </SettingsPanel>
    <details class="text-[13px] text-[var(--csp-text-muted)]" data-testid="runtime-info">
      <summary class="cursor-pointer py-3">{{ uiText('本机偏好信息', 'Local preference information') }}</summary>
      <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
        <dt>{{ uiText('主题', 'Theme') }}</dt><dd>{{ t(`themes.${currentTheme}`) }}</dd>
        <dt>{{ uiText('语言', 'Language') }}</dt><dd>{{ currentLocale }}</dd>
      </dl>
    </details>
  </div>
</template>
