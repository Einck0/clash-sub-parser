import { createI18n } from 'vue-i18n'
import { readStorage, writeStorage } from '../api/storage'
import { en, zh } from './messages'
export type Locale = 'zh-CN' | 'en-US'
export interface MessageTree { [key: string]: string | MessageTree }
export function createAppI18n(initial?: Locale, catalog: { zh: MessageTree; en: MessageTree } = { zh, en }) {
  const saved = readStorage('localStorage', 'csp.locale')
  return createI18n({ legacy: false, locale: initial ?? (saved === 'en-US' ? 'en-US' : 'zh-CN'), fallbackLocale: 'en-US', messages: { 'zh-CN': catalog.zh, 'en-US': catalog.en } })
}
export function persistLocale(locale: string) {
  if (locale !== 'zh-CN' && locale !== 'en-US') return
  document.documentElement.lang = locale
  writeStorage('localStorage', 'csp.locale', locale)
}
