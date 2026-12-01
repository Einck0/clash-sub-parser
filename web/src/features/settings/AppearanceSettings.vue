<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { CheckIcon } from '@heroicons/vue/24/outline'
import { t, getLocale, setLocale, type Locale } from '../../locales'
import { uiText } from '../../locales/redesign'
import { applyTheme, getStoredTheme, THEME_NAMES, type ThemeName } from '../../theme'
const router = useRouter()
const currentLocale = ref<Locale>(getLocale())
const currentTheme = ref<ThemeName>(getStoredTheme())
function themeLabel(theme: ThemeName): string { return t(`themes.${theme}`) }
function handleLocaleChange(locale: Locale) { currentLocale.value = locale; setLocale(locale) }
function handleThemeChange(theme: ThemeName) { currentTheme.value = theme; applyTheme(theme) }
function goToDns() { void router.push('/dns') }
</script>
<template>
  <div class="space-y-7" data-testid="appearance-settings">
    <p class="text-sm text-base-content/65">{{ uiText('主题与语言即时生效，仅保存在当前浏览器，无需保存。', 'Theme and language apply immediately in this browser. No save is needed.') }}</p>
    <section class="csp-settings-section space-y-4" data-testid="theme-settings-card">
      <header><h2 class="csp-section-title">{{ t('settings.themeTitle') }}</h2><p class="text-xs text-base-content/65 mt-1">{{ t('settings.themeSubtitle') }}</p></header>
      <div class="grid grid-cols-2 sm:grid-cols-3 xl:grid-cols-4 gap-2"><button v-for="theme in THEME_NAMES" :key="theme" type="button" class="flex items-center justify-between border rounded-md px-3 py-3 gap-2 text-sm" :class="currentTheme === theme ? 'border-primary bg-base-200' : 'border-base-300'" :aria-pressed="currentTheme === theme" @click="handleThemeChange(theme)"><span>{{ themeLabel(theme) }}</span><CheckIcon v-if="currentTheme === theme" class="w-4 h-4" /></button></div>
    </section>
    <section class="csp-settings-section space-y-4" data-testid="language-settings-card"><header><h2 class="csp-section-title">{{ t('settings.languageTitle') }}</h2><p class="text-xs text-base-content/65 mt-1">{{ t('settings.languageSubtitle') }}</p></header><div class="flex flex-wrap gap-2"><button type="button" class="btn btn-sm" :class="currentLocale === 'zh-CN' ? 'btn-primary' : 'btn-outline'" :aria-pressed="currentLocale === 'zh-CN'" @click="handleLocaleChange('zh-CN')">简体中文</button><button type="button" class="btn btn-sm" :class="currentLocale === 'en-US' ? 'btn-primary' : 'btn-outline'" :aria-pressed="currentLocale === 'en-US'" @click="handleLocaleChange('en-US')">English</button></div></section>
    <details class="text-xs text-base-content/65" data-testid="runtime-info"><summary class="cursor-pointer">{{ uiText('本机偏好信息', 'Local preference information') }}</summary><dl class="grid grid-cols-2 gap-2 pt-3"><dt>{{ uiText('主题', 'Theme') }}</dt><dd>{{ themeLabel(currentTheme) }}</dd><dt>{{ uiText('语言', 'Language') }}</dt><dd>{{ currentLocale }}</dd></dl></details>
    <div class="flex flex-wrap items-center justify-between gap-3 text-sm" data-testid="settings-dns-card"><p class="text-base-content/65">{{ uiText('解析服务器与 DNS 分流在独立工作区管理。', 'Resolvers and DNS routing have their own workspace.') }}</p><button type="button" class="btn btn-sm btn-ghost" data-testid="jump-to-dns-btn" @click="goToDns">{{ t('settings.dnsJumpBtn') }}</button></div>
  </div>
</template>
