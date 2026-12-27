import { ref } from 'vue'

export type Locale = 'zh-CN' | 'en-US'
export type Theme = 'light' | 'dark'

function preference(name: string): string | null {
  try { return window.localStorage.getItem(`csp.ui.${name}`) } catch { return null }
}
function persist(name: string, value: string) {
  try { window.localStorage.setItem(`csp.ui.${name}`, value) } catch { /* tab only */ }
}

const savedTheme = preference('theme')
const savedLocale = preference('locale')
export const locale = ref<Locale>(savedLocale === 'en-US' ? 'en-US' : 'zh-CN')
export const theme = ref<Theme>(savedTheme === 'dark' || savedTheme === 'light'
  ? savedTheme
  : typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')

function reflect() {
  if (typeof document === 'undefined') return
  document.documentElement.lang = locale.value
  document.documentElement.dataset.theme = theme.value
}
reflect()

export function setLocale(value: Locale) {
  locale.value = value
  reflect()
  persist('locale', value)
}
export function setTheme(value: Theme) {
  theme.value = value
  reflect()
  persist('theme', value)
}
export function t(zh: string, en: string) {
  return locale.value === 'zh-CN' ? zh : en
}
