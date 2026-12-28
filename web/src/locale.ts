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
const systemTheme = typeof window === 'undefined' ? undefined : window.matchMedia?.('(prefers-color-scheme: dark)')
export const locale = ref<Locale>(savedLocale === 'en-US' ? 'en-US' : 'zh-CN')
export const theme = ref<Theme>(savedTheme === 'dark' || savedTheme === 'light'
  ? savedTheme
  : systemTheme?.matches ? 'dark' : 'light')

function reflect() {
  if (typeof document === 'undefined') return
  document.documentElement.lang = locale.value
  document.documentElement.dataset.theme = theme.value
}
reflect()
function followSystem(event: MediaQueryListEvent) {
  theme.value = event.matches ? 'dark' : 'light'
  reflect()
}
if (savedTheme !== 'light' && savedTheme !== 'dark') systemTheme?.addEventListener?.('change', followSystem)

export function setLocale(value: Locale) {
  locale.value = value
  reflect()
  persist('locale', value)
}
export function setTheme(value: Theme) {
  systemTheme?.removeEventListener?.('change', followSystem)
  theme.value = value
  reflect()
  persist('theme', value)
}
export function t(zh: string, en: string) {
  return locale.value === 'zh-CN' ? zh : en
}
