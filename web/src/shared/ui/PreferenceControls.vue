<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAppearance, type ThemePreference, type NavigationPreference } from './appearance'
import { persistLocale } from '../i18n'
const { t, locale } = useI18n()
const { preference, navigation, setTheme, setNavigation } = useAppearance()
function changeLocale(event: Event) { locale.value = (event.target as HTMLSelectElement).value; persistLocale(locale.value) }
function changeTheme(event: Event) { setTheme((event.target as HTMLSelectElement).value as ThemePreference) }
function changeNavigation(event: Event) { setNavigation((event.target as HTMLSelectElement).value as NavigationPreference) }
</script>

<template>
  <div class="preference-controls">
    <label class="field-label">{{ t('appearance.language') }}
      <select :value="locale" @change="changeLocale"><option value="zh-CN">简体中文</option><option value="en-US">English</option></select>
    </label>
    <label class="field-label">{{ t('appearance.theme') }}
      <select :value="preference" @change="changeTheme"><option value="system">{{ t('appearance.system') }}</option><option value="light">{{ t('appearance.light') }}</option><option value="dark">{{ t('appearance.dark') }}</option></select>
    </label>
    <label class="field-label">{{ t('appearance.navigation') }}
      <select :value="navigation" data-testid="navigation-preference" @change="changeNavigation"><option value="expanded">{{ t('appearance.expanded') }}</option><option value="compact">{{ t('appearance.compact') }}</option></select>
      <small class="muted">{{ t('appearance.navigationHint') }}</small>
    </label>
  </div>
</template>
