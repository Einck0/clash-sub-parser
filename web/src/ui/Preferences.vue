<script setup lang="ts">
import { locale, setLocale, setTheme, t, theme } from '@/locale'
</script>

<template>
  <button type="button" class="ghost" :aria-label="t('切换至英语','Switch to Chinese')" @click="setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')">
    {{ t('EN', '中文') }}
  </button>
  <button type="button" class="square ghost" :aria-label="theme === 'light' ? t('切换至暗色','Use dark theme') : t('切换至亮色','Use light theme')"
    @click="setTheme(theme === 'light' ? 'dark' : 'light')">
    <svg v-if="theme === 'light'" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14A9 9 0 0 1 10 3a9 9 0 1 0 10 11Z"/></svg>
    <svg v-else viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 1v4m0 14v4M1 12h4m14 0h4M4 4l3 3m10 10 3 3M4 20l3-3M17 7l3-3"/></svg>
  </button>
</template>
