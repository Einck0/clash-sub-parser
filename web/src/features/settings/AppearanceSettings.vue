<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { CheckIcon } from '@heroicons/vue/24/outline'
import { t, getLocale, setLocale, type Locale } from '../../locales'
import { uiText } from '../../locales/redesign'
import { applyTheme, currentTheme, getStoredTheme, THEME_NAMES, type ThemeName } from '../../theme'
const currentLocale = ref<Locale>(getLocale())
onMounted(() => { currentTheme.value = getStoredTheme() })
const THEME_SWATCHES: Record<ThemeName, [string, string]> = {
  light: ['#f7f8fa', '#4f56c8'],
  dark: ['#12141a', '#6b76e8'],
  dim: ['#1d232a', '#6874e6'],
  nord: ['#eceff4', '#5e81ac'],
  dracula: ['#282a36', '#bd93f9'],
  cupcake: ['#faf7f5', '#65c3c8'],
  cyberpunk: ['#ffee00', '#ff00a0'],
}
function themeLabel(theme: ThemeName): string { return t(`themes.${theme}`) }
function handleLocaleChange(locale: Locale) { currentLocale.value = locale; setLocale(locale) }
function handleThemeChange(theme: ThemeName) { applyTheme(theme) }
</script>
<template>
  <div class="space-y-6" data-testid="appearance-settings">
    <p class="text-xs sm:text-sm text-[var(--csp-text-muted)]">{{ uiText('主题与语言即时生效，仅保存在当前浏览器，无需保存。', 'Theme and language apply immediately in this browser. No save is needed.') }}</p>
    <section class="csp-settings-section space-y-3" data-testid="theme-settings-card">
      <header><h2 class="csp-section-title">{{ t('settings.themeTitle') }}</h2><p class="text-xs text-[var(--csp-text-muted)] mt-1">{{ t('settings.themeSubtitle') }}</p></header>
      <div class="grid grid-cols-2 sm:grid-cols-3 xl:grid-cols-4 gap-2"><button v-for="theme in THEME_NAMES" :key="theme" type="button" class="flex items-center justify-between border rounded-lg px-3 py-2.5 gap-2 text-[13px] transition-colors" :class="currentTheme === theme ? 'border-primary/70 bg-[var(--csp-surface-active)] font-medium' : 'border-[var(--csp-border)] bg-[var(--csp-surface)] hover:bg-[var(--csp-row-hover)]'" :aria-pressed="currentTheme === theme" @click="handleThemeChange(theme)"><span class="flex items-center gap-2 min-w-0"><span class="inline-flex items-center -space-x-1 shrink-0" aria-hidden="true"><span class="w-3 h-3 rounded-full border border-black/15" :style="{ backgroundColor: THEME_SWATCHES[theme][0] }" /><span class="w-3 h-3 rounded-full border border-black/15" :style="{ backgroundColor: THEME_SWATCHES[theme][1] }" /></span><span class="truncate">{{ themeLabel(theme) }}</span></span><CheckIcon v-if="currentTheme === theme" class="w-3.5 h-3.5 text-primary shrink-0" /></button></div>
    </section>
    <section class="csp-settings-section space-y-3" data-testid="language-settings-card"><header><h2 class="csp-section-title">{{ t('settings.languageTitle') }}</h2><p class="text-xs text-[var(--csp-text-muted)] mt-1">{{ t('settings.languageSubtitle') }}</p></header><div class="csp-tabs" role="group"><button type="button" class="csp-tab" :class="{ 'csp-tab-active': currentLocale === 'zh-CN' }" :aria-pressed="currentLocale === 'zh-CN'" @click="handleLocaleChange('zh-CN')">简体中文</button><button type="button" class="csp-tab" :class="{ 'csp-tab-active': currentLocale === 'en-US' }" :aria-pressed="currentLocale === 'en-US'" @click="handleLocaleChange('en-US')">English</button></div></section>
    <details class="text-xs text-[var(--csp-text-muted)]" data-testid="runtime-info"><summary class="cursor-pointer">{{ uiText('本机偏好信息', 'Local preference information') }}</summary><dl class="grid grid-cols-2 gap-2 pt-3"><dt>{{ uiText('主题', 'Theme') }}</dt><dd>{{ themeLabel(currentTheme) }}</dd><dt>{{ uiText('语言', 'Language') }}</dt><dd>{{ currentLocale }}</dd></dl></details>
  </div>
</template>
