import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { syncDistToWebassets } from './buildGate'

describe('webassets copy gate', () => {
  let root: string
  let srcDir: string
  let target: string
  beforeEach(() => {
    root = fs.mkdtempSync(path.join(os.tmpdir(), 'csp-assets-test-'))
    srcDir = path.join(root, 'source')
    target = path.join(root, 'target')
    fs.mkdirSync(path.join(srcDir, 'assets'), { recursive: true })
    fs.mkdirSync(target)
    fs.writeFileSync(path.join(srcDir, 'index.html'), '<script type="module" src="/assets/app.js"></script><link rel="stylesheet" href="/assets/app.css">')
    fs.writeFileSync(path.join(srcDir, 'assets/app.js'), 'console.log("entry")')
    fs.writeFileSync(path.join(srcDir, 'assets/app.css'), 'body{color:#161616}')
    fs.writeFileSync(path.join(target, 'sentinel'), 'preserve')
  })
  afterEach(() => fs.rmSync(root, { recursive: true, force: true }))

  it.each([{}, { COPY_WEBASSETS: '0' }, { COPY_WEBASSETS: '1', NO_COPY_WEBASSETS: '1' }])('preserves target without opt-in or when disabled: %j', env => {
    expect(syncDistToWebassets({ srcDir, defaultTargetDir: target, env })).toBe(false)
    expect(fs.readFileSync(path.join(target, 'sentinel'), 'utf8')).toBe('preserve')
    expect(fs.readdirSync(target)).toEqual(['sentinel'])
  })
  it('replaces the selected isolated target with byte-identical entry assets', () => {
    const override = path.join(root, 'override')
    expect(syncDistToWebassets({ srcDir, defaultTargetDir: target, env: { COPY_WEBASSETS: '1', WEBASSETS_DIST_DIR: override } })).toBe(true)
    for (const file of ['index.html', 'assets/app.js', 'assets/app.css']) {
      expect(fs.readFileSync(path.join(override, file))).toEqual(fs.readFileSync(path.join(srcDir, file)))
    }
    expect(fs.readFileSync(path.join(target, 'sentinel'), 'utf8')).toBe('preserve')
    expect(syncDistToWebassets({ srcDir, defaultTargetDir: target, env: { COPY_WEBASSETS: '1' } })).toBe(true)
    expect(fs.existsSync(path.join(target, 'sentinel'))).toBe(false)
  })
  it('leaves the target untouched if the build output does not exist', () => {
    expect(syncDistToWebassets({ srcDir: path.join(root, 'missing'), defaultTargetDir: target, env: { COPY_WEBASSETS: '1' } })).toBe(false)
    expect(fs.readFileSync(path.join(target, 'sentinel'), 'utf8')).toBe('preserve')
  })
  it('wires the build-only plugin to the same gate', () => {
    const config = fs.readFileSync(path.resolve(__dirname, '../vite.config.ts'), 'utf8')
    expect(config).toMatch(/apply:\s*['"]build['"]/)
    expect(config).toContain('syncDistToWebassets')
  })
})
