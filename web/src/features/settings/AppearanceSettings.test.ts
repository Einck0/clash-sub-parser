// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import AppearanceSettings from './AppearanceSettings.vue'
import { currentLocale, setLocale } from '../../locales'
import { applyTheme, currentTheme, THEME_NAMES } from '../../theme'

describe('live browser preferences', () => {
  let app: ReturnType<typeof createApp>
  let root: HTMLDivElement
  beforeEach(() => {
    setLocale('zh-CN')
    applyTheme('dark')
    root = document.createElement('div')
    document.body.append(root)
    app = createApp({ render: () => h(AppearanceSettings) })
    app.mount(root)
  })
  afterEach(() => {
    app.unmount()
    root.remove()
    vi.restoreAllMocks()
    setLocale('zh-CN')
    applyTheme('dark')
    localStorage.clear()
  })

  it('reflects header preference changes and applies all seven themes without server saves', async () => {
    const languageButtons = [...root.querySelectorAll<HTMLButtonElement>('[data-testid="language-settings-card"] button')]
    setLocale('en-US')
    await nextTick()
    expect(languageButtons.map(button => button.getAttribute('aria-pressed'))).toEqual(['false', 'true'])
    languageButtons[0]!.click()
    expect(currentLocale.value).toBe('zh-CN')
    const themes = [...root.querySelectorAll<HTMLButtonElement>('[data-testid="theme-settings-card"] button')]
    expect(themes).toHaveLength(7)
    for (const [index, button] of themes.entries()) {
      button.click()
      await nextTick()
      expect(currentTheme.value).toBe(THEME_NAMES[index])
      expect(document.documentElement.getAttribute('data-theme')).toBe(THEME_NAMES[index])
      expect(themes.filter(theme => theme.getAttribute('aria-pressed') === 'true')).toEqual([button])
    }
    applyTheme('light')
    await nextTick()
    expect(themes[0]!.getAttribute('aria-pressed')).toBe('true')
  })

  it('keeps changes in memory when browser storage rejects persistence', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('Denied', 'SecurityError') })
    const english = root.querySelector<HTMLButtonElement>('[lang="en-US"]')!
    english.click()
    const theme = root.querySelector<HTMLButtonElement>('[data-testid="theme-settings-card"] button')!
    theme.click()
    await nextTick()
    expect(currentLocale.value).toBe('en-US')
    expect(english.getAttribute('aria-pressed')).toBe('true')
    expect(theme.getAttribute('aria-pressed')).toBe('true')
    expect(document.documentElement.getAttribute('data-theme')).toBe('light')
  })
})
