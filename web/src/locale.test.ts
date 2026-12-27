// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { locale, setLocale, setTheme, t, theme } from './locale'

afterEach(() => {
  vi.restoreAllMocks()
  setLocale('zh-CN')
  setTheme('light')
  localStorage.clear()
})

describe('locale and theme preferences', () => {
  it('updates reactive text and document attributes', () => {
    setLocale('en-US')
    setTheme('dark')
    expect(locale.value).toBe('en-US')
    expect(theme.value).toBe('dark')
    expect(t('节点', 'Nodes')).toBe('Nodes')
    expect(document.documentElement.lang).toBe('en-US')
    expect(document.documentElement.dataset.theme).toBe('dark')
    setLocale('zh-CN')
    setTheme('light')
    expect(t('节点', 'Nodes')).toBe('节点')
    expect(document.documentElement.lang).toBe('zh-CN')
    expect(document.documentElement.dataset.theme).toBe('light')
  })

  it('continues to update the UI when storage rejects writes', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked') })
    expect(() => { setLocale('en-US'); setTheme('dark') }).not.toThrow()
    expect(t('节点', 'Nodes')).toBe('Nodes')
    expect(document.documentElement.lang).toBe('en-US')
    expect(document.documentElement.dataset.theme).toBe('dark')
  })
})
