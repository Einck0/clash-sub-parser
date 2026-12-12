import { ref } from 'vue'

export const THEME_STORAGE_KEY = 'csp_theme'
export const THEME_NAMES = ['light', 'dark', 'dim', 'cyberpunk', 'cupcake', 'dracula', 'nord'] as const
export type ThemeName = (typeof THEME_NAMES)[number]
export const DEFAULT_THEME: ThemeName = 'dark'
export const currentTheme = ref<ThemeName>(DEFAULT_THEME)

type StorageLike = Pick<Storage, 'getItem' | 'setItem'>
type ThemeStorage = Pick<Storage, 'getItem'>
type DocumentLike = { documentElement: Pick<HTMLElement, 'setAttribute'> }

const browserStorage = (): StorageLike | undefined => {
  if (typeof window === 'undefined') return undefined
  try {
    return window.localStorage
  } catch {
    return undefined
  }
}

export function isThemeName(value: string | null | undefined): value is ThemeName {
  return value !== null && value !== undefined && (THEME_NAMES as readonly string[]).includes(value)
}

function preferredTheme(): ThemeName {
  if (typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: light)').matches) return 'light'
  return DEFAULT_THEME
}

export function getStoredTheme(storage: ThemeStorage | undefined = browserStorage()): ThemeName {
  if (!storage) return currentTheme.value
  try {
    const stored = storage?.getItem(THEME_STORAGE_KEY)
    if (isThemeName(stored)) return stored
  } catch {
    // A choice made in this tab may not have been persisted.
    return currentTheme.value
  }
  return preferredTheme()
}

export function initTheme(): void {
  // Reading the system default must not turn it into an explicit preference.
  currentTheme.value = getStoredTheme()
  document.documentElement.setAttribute('data-theme', currentTheme.value)
}

export function applyTheme(
  theme: ThemeName,
  documentLike: DocumentLike | undefined = typeof document === 'undefined' ? undefined : document,
  storage: Pick<Storage, 'setItem'> | undefined = browserStorage(),
): void {
  currentTheme.value = theme
  documentLike?.documentElement.setAttribute('data-theme', theme)
  try {
    storage?.setItem(THEME_STORAGE_KEY, theme)
  } catch {
    // Browser privacy settings can disable persistence without disabling themes
  }
}
