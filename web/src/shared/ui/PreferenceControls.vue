<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAppearance, type ThemePreference } from './appearance'
import { persistLocale } from '../i18n'
const { t, locale } = useI18n()
const { preference, setTheme } = useAppearance()
function changeLocale(event: Event) { locale.value = (event.target as HTMLSelectElement).value; persistLocale(locale.value) }
function changeTheme(event: Event) { setTheme((event.target as HTMLSelectElement).value as ThemePreference) }
</script>

<template>
  <div class="preference-controls">
    <label class="field-label">{{ t('appearance.language') }}
      <select :value="locale" @change="changeLocale"><option value="zh-CN">简体中文</option><option value="en-US">English</option></select>
    </label>
    <label class="field-label">{{ t('appearance.theme') }}
      <select :value="preference" @change="changeTheme"><option value="system">{{ t('appearance.system') }}</option><option value="light">{{ t('appearance.light') }}</option><option value="dark">{{ t('appearance.dark') }}</option></select>
    </label>
  </div>
</template>
