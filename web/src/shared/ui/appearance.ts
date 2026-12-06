import { inject, readonly, ref, type InjectionKey } from 'vue'
import { readStorage, writeStorage } from '../api/storage'
export type ThemePreference = 'system' | 'light' | 'dark'
export type NavigationPreference = 'expanded' | 'compact'
export function createAppearance() {
  const stored = readStorage('localStorage', 'csp.appearance')
  const preference = ref<ThemePreference>(stored === 'light' || stored === 'dark' ? stored : 'system')
  const navigation = ref<NavigationPreference>(readStorage('localStorage', 'csp.navigation') === 'compact' ? 'compact' : 'expanded')
  const media = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null
  function apply() {
    const theme = preference.value === 'system' ? (media?.matches ? 'dark' : 'light') : preference.value
    document.documentElement.dataset.theme = theme
    document.documentElement.style.colorScheme = theme
  }
  function setTheme(next: ThemePreference) { preference.value = next; writeStorage('localStorage', 'csp.appearance', next); apply() }
  function setNavigation(next: NavigationPreference) { navigation.value = next; writeStorage('localStorage', 'csp.navigation', next) }
  media?.addEventListener('change', apply)
  apply()
  return { preference: readonly(preference), navigation: readonly(navigation), setTheme, setNavigation, dispose: () => media?.removeEventListener('change', apply) }
}
export type Appearance = ReturnType<typeof createAppearance>
export const appearanceKey: InjectionKey<Appearance> = Symbol('csp.appearance')
export function useAppearance() {
  const appearance = inject(appearanceKey)
  if (!appearance) throw new Error('CSP appearance provider is missing')
  return appearance
}
