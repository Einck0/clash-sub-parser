// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { createAppearance, type Appearance } from './appearance'
import { en, zh } from '../i18n/messages'
// The native npm/Vitest command runs with web as cwd. Do not use Vite's
// transformed asset URL semantics for a Node filesystem read.
const html = readFileSync(resolve(process.cwd(), 'index.html'), 'utf8')
const earlyScript = html.match(/<script>([\s\S]*?)<\/script>/)![1]!

describe('first-frame appearance and bilingual messages', () => {
  let appearance: Appearance | undefined
  beforeEach(() => {
    localStorage.clear()
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  })
  afterEach(() => { appearance?.dispose(); vi.restoreAllMocks(); vi.unstubAllGlobals() })
  it.each(['light', 'dark', 'system'])('keeps the head-script and provider theme consistent for %s', preference => {
    localStorage.setItem('csp.appearance', preference)
    new Function(earlyScript)()
    const initial = document.documentElement.dataset.theme
    appearance = createAppearance()
    expect(document.documentElement.dataset.theme).toBe(initial)
    expect(initial).toBe(preference === 'light' ? 'light' : 'dark')
  })
  it('uses the system preference even when storage is denied', () => {
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => { throw new Error('denied') })
    new Function(earlyScript)()
    appearance = createAppearance()
    expect(document.documentElement.dataset.theme).toBe('dark')
    appearance.setTheme('light')
    expect(document.documentElement.dataset.theme).toBe('light')
  })
  it('has exactly matching, non-empty message keys in both locales', () => {
    function keys(record: object, prefix = ''): string[] {
      return Object.entries(record).flatMap(([key, value]) => typeof value === 'string' ? (expect(value.trim()).not.toBe(''), [`${prefix}${key}`]) : keys(value, `${prefix}${key}.`))
    }
    expect(keys(zh).sort()).toEqual(keys(en).sort())
  })
})
