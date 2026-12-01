// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import yaml from 'js-yaml'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import { useDnsDraft, serializeDraftToYaml } from './useDnsDraft'
import type { DnsSettings, ValidatedDns } from './dnsTypes'
import { probeFixture } from './dnsProbe.fixtures'

const createMockSettings = (overrides?: Partial<DnsSettings>): DnsSettings => ({
  enabled: true,
  raw_yaml: 'dns:\n  enable: true\n  nameserver:\n    - 1.1.1.1\n',
  revision: 5,
  updated_at: '2026-10-22T05:00:00Z',
  source: 'saved',
  probe: probeFixture({ settings_revision: 5 }),
  config: {
    enable: true,
    ipv6: false,
    'enhanced-mode': 'fake-ip',
    listen: '0.0.0.0:1053',
    'fake-ip-range': '198.18.0.1/16',
    'cache-algorithm': 'arc',
    'use-hosts': true,
    'use-system-hosts': false,
    'respect-rules': true,
    'prefer-h3': false,
    'direct-nameserver-follow-policy': false,
    nameserver: ['1.1.1.1', '8.8.8.8'],
    'default-nameserver': ['114.114.114.114'],
    fallback: ['8.8.4.4'],
    'proxy-server-nameserver': ['1.0.0.1'],
    'direct-nameserver': ['223.5.5.5'],
    'fake-ip-filter': ['*.lan', '+.local'],
    'nameserver-policy': { 'geosite:cn': '223.5.5.5' },
    'fallback-filter': { geoip: true, ipcidr: ['240.0.0.0/4'] },
    'proxy-server-nameserver-policy': { 'domain:proxy.lan': '1.0.0.1' },
    // Custom unknown nested keys that must be preserved with zero loss
    custom_extension: 'preserve-me',
    extra_nested: { deep: { key: 42 }, arr: [1, 2, 3] },
  },
  ...overrides,
})

describe('useDnsDraft', () => {
  let mockSettings: DnsSettings

  beforeEach(() => {
    setLocale('zh-CN')
    mockSettings = createMockSettings()
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/settings/dns') {
        return { ...mockSettings }
      }
      throw new Error(`Unexpected GET: ${path}`)
    })
    vi.spyOn(api, 'post').mockImplementation(async (path: string, body: any) => {
      if (path === '/api/v1/settings/dns/validate') {
        let parsed: Record<string, unknown> = {}
        try {
          parsed = (yaml.load(body.raw_yaml) as Record<string, unknown>) || {}
        } catch {
          parsed = { enable: body.enabled }
        }
        return {
          raw_yaml: String(body.raw_yaml),
          config: parsed,
          probe: probeFixture({ source: 'draft', settings_revision: 0 }),
        }
      }
      throw new Error(`Unexpected POST: ${path}`)
    })
    vi.spyOn(api, 'put').mockImplementation(async (path: string, body: any) => {
      if (path === '/api/v1/settings/dns') {
        mockSettings = {
          ...mockSettings,
          enabled: body.enabled !== undefined ? body.enabled : mockSettings.enabled,
          raw_yaml: body.raw_yaml,
          revision: mockSettings.revision + 1,
          probe: { ...mockSettings.probe, source: 'saved', settings_revision: mockSettings.revision + 1 },
          config: { ...(yaml.load(body.raw_yaml) as Record<string, unknown>), enable: body.enabled },
        }
        return { ...mockSettings }
      }
      throw new Error(`Unexpected PUT: ${path}`)
    })
  })

  afterEach(() => {
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  it('keeps GET evidence and unsaved preview evidence in separate immutable snapshots', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    const savedProbe = probeFixture({ settings_revision: 5 })
    draft.setBool('prefer-h3', true)
    const validated: ValidatedDns = {
      raw_yaml: serializeDraftToYaml(draft.draft.value, true),
      config: { ...draft.draft.value },
      probe: probeFixture({ source: 'draft', settings_revision: 0, state: 'unsupported', diagnostics: [{ code: 'unsupported_h3', field: 'prefer-h3' }] }),
    }
    vi.mocked(api.post).mockResolvedValueOnce(validated)
    await draft.preview()

    expect(draft.previewProbe.value).toEqual(validated.probe)
    expect(draft.settings.value?.probe).toEqual(savedProbe)
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.dirty.value).toBe(true)
    expect(api.put).not.toHaveBeenCalled()
    validated.probe.diagnostics.length = 0
    expect(draft.previewProbe.value?.diagnostics).toHaveLength(1)
    draft.setPendingListInput('nameserver', 'system')
    expect(draft.isPreviewStale.value).toBe(true)
    expect(draft.previewProbe.value?.source).toBe('draft')
    draft.dismissPreview()
    expect(draft.previewProbe.value).toBeNull()
    expect(draft.pendingListInputs.value.nameserver).toBe('system')
  })

  it('adopts the confirmation GET evidence without treating runtime metadata changes as a config conflict', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    await draft.preview()
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.get).mockImplementationOnce(async () => ({
      ...mockSettings,
      probe: probeFixture({ settings_revision: 6, state: 'unavailable', diagnostics: [{ code: 'missing_system_hosts_snapshot', field: 'use-system-hosts' }] }),
    }))
    await draft.save()

    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.settings.value?.probe.state).toBe('unavailable')
    expect(draft.settings.value?.probe.generation).toBeNull()
    expect(draft.saveConflict.value).toBe(false)
    expect(draft.dirty.value).toBe(false)
    expect(draft.previewProbe.value).toBeNull()
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('discards preview capability evidence after the owning scope is disposed', async () => {
    const scope = effectScope()
    const draft = scope.run(() => useDnsDraft())!
    await draft.load(true)
    let finish!: (value: ValidatedDns) => void
    vi.mocked(api.post).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const previewing = draft.preview()
    scope.stop()
    finish({ raw_yaml: 'enable: true', config: { enable: true }, probe: probeFixture({ source: 'draft', settings_revision: 0 }) })
    await previewing
    expect(draft.previewProbe.value).toBeNull()
    expect(draft.previewYaml.value).toBe('')
    expect(draft.settings.value?.probe.source).toBe('saved')
  })

  it('protects pending entries from reload and blocks preview/save without silently adding them', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setPendingListInput('proxy-server-nameserver', 'https://resolver.example/dns-query#DIRECT')

    expect(draft.dirty.value).toBe(true)
    expect(draft.getList('proxy-server-nameserver')).toEqual(['1.0.0.1'])
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false)
    await draft.load(false)
    expect(confirm).toHaveBeenCalled()
    expect(api.get).toHaveBeenCalledTimes(1)
    await draft.preview()
    await draft.save()
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
    expect(draft.pendingListInputs.value['proxy-server-nameserver']).toContain('#DIRECT')

    await draft.switchMode('raw')
    await draft.switchMode('visual')
    expect(draft.pendingListInputs.value['proxy-server-nameserver']).toContain('#DIRECT')
    draft.setPendingListInput('proxy-server-nameserver', '')
    expect(draft.dirty.value).toBe(false)

    draft.setPendingListInput('nameserver', '9.9.9.9')
    confirm.mockReturnValueOnce(true)
    await draft.load(false)
    expect(draft.pendingListInputs.value).toEqual({})
    expect(draft.dirty.value).toBe(false)
  })

  it('does not erase a new pending entry while confirming a write already in flight', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    let resolveRead!: (settings: DnsSettings) => void
    let readStarted!: () => void
    const reading = new Promise<void>((resolve) => { readStarted = resolve })
    vi.mocked(api.get).mockImplementationOnce(() => {
      readStarted()
      return new Promise((resolve) => { resolveRead = resolve })
    })
    const saving = draft.save()
    await reading
    draft.setPendingListInput('nameserver', 'https://resolver.example/dns-query')
    resolveRead({ ...mockSettings })
    await saving

    expect(draft.pendingListInputs.value.nameserver).toContain('resolver.example')
    expect(draft.dirty.value).toBe(true)
    expect(draft.settings.value?.revision).toBe(6)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it.each(['resolve', 'reject'] as const)('does not reopen or report a dismissed preview after late %s', async (outcome) => {
    const draft = useDnsDraft()
    await draft.load(true)
    await draft.preview()
    let resolvePreview!: (value: any) => void
    let rejectPreview!: (reason: Error) => void
    vi.mocked(api.post).mockImplementationOnce(() => new Promise((resolve, reject) => {
      resolvePreview = resolve
      rejectPreview = reject
    }))
    const pendingPreview = draft.preview()
    draft.dismissPreview()
    if (outcome === 'resolve') resolvePreview({ raw_yaml: 'late: true', config: { late: true }, probe: probeFixture({ source: 'draft', settings_revision: 0 }) })
    else rejectPreview(new Error('late preview failure'))
    await pendingPreview

    expect(draft.previewYaml.value).toBe('')
    expect(draft.previewProbe.value).toBeNull()
    expect(draft.error.value).toBe('')
    expect(draft.previewing.value).toBe(false)
  })

  it('invalidates a save when its owning component scope is disposed before validation returns', async () => {
    const scope = effectScope()
    const draft = scope.run(() => useDnsDraft())!
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    let resolveValidation!: (value: any) => void
    vi.mocked(api.post).mockImplementationOnce(() => new Promise((resolve) => { resolveValidation = resolve }))
    const saving = draft.save()
    scope.stop()
    resolveValidation({ raw_yaml: 'listen: 127.0.0.1:5353\n', config: { listen: '127.0.0.1:5353' } })
    await saving

    expect(api.put).not.toHaveBeenCalled()
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.saving.value).toBe(false)
  })

  it('does not issue a confirmation GET after its scope is disposed during an accepted PUT', async () => {
    const scope = effectScope()
    const draft = scope.run(() => useDnsDraft())!
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    let resolveWrite!: (value: DnsSettings) => void
    let writeStarted!: () => void
    const writing = new Promise<void>((resolve) => { writeStarted = resolve })
    vi.mocked(api.put).mockImplementationOnce(() => {
      writeStarted()
      return new Promise((resolve) => { resolveWrite = resolve })
    })
    const saving = draft.save()
    await writing
    scope.stop()
    resolveWrite(createMockSettings({ revision: 6 }))
    await saving

    expect(api.get).toHaveBeenCalledTimes(1)
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.notice.value).toBe('')
  })

  it('preserves disabled DNS, all resolver roles, URI fragments and extensions through visual/YAML/save', async () => {
    mockSettings = createMockSettings({ enabled: false })
    mockSettings.config = {
      ...mockSettings.config,
      enable: false,
      nameserver: ['https://resolver.example/dns-query#DIRECT'],
      'default-nameserver': ['192.0.2.53'],
      'proxy-server-nameserver': ['system', 'https://node-resolver.example/dns-query#DIRECT&h3=true'],
      'direct-nameserver': ['tls://192.0.2.54:853'],
      fallback: ['https://fallback.example/dns-query'],
      'x-profile': { untouched: true, nested: ['2026-11-29', { port: 53 }] },
    }
    const expectedConfig = structuredClone(mockSettings.config)
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    await draft.switchMode('raw')
    await draft.switchMode('visual')
    await draft.preview()
    await draft.save()

    expect(draft.enabled.value).toBe(false)
    expect(draft.settings.value?.config).toEqual({ ...expectedConfig, listen: '127.0.0.1:5353' })
    expect(draft.dirty.value).toBe(false)
    expect(api.put).toHaveBeenCalledWith('/api/v1/settings/dns', expect.objectContaining({ enabled: false, expected_revision: 5 }))
  })

  it('keeps the page uninitialized and blocks save after the initial read fails', async () => {
    const draft = useDnsDraft()
    vi.mocked(api.get).mockRejectedValueOnce(new Error('DNS settings unavailable'))

    await draft.load(true)
    await draft.save()

    expect(draft.settings.value).toBeNull()
    expect(draft.error.value).toContain('DNS settings unavailable')
    expect(draft.dirty.value).toBe(false)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('preserves unknown own keys named __proto__ when cloning and editing the draft', async () => {
    const draft = useDnsDraft()
    const config = JSON.parse('{"__proto__":{"kept":true},"listen":"0.0.0.0:1053"}')
    draft.apply({ ...mockSettings, config })

    expect(Object.hasOwn(draft.draft.value, '__proto__')).toBe(true)
    expect((draft.draft.value['__proto__'] as Record<string, unknown>).kept).toBe(true)
    draft.setString('listen', '127.0.0.1:5353')
    expect(Object.hasOwn(draft.draft.value, '__proto__')).toBe(true)
    expect((draft.draft.value['__proto__'] as Record<string, unknown>).kept).toBe(true)
    expect(serializeDraftToYaml(draft.draft.value, true)).toContain('__proto__:')
  })

  it.each([
    ['zh-CN', 'DNS 保存已受理，暂时无法确认结果。草稿已保留，请点击“确认保存结果”，不要重复提交。'],
    ['en-US', 'The DNS save was accepted, but its result could not be confirmed. Your draft is kept; choose “Confirm save” instead of submitting again.'],
  ] as const)('explains accepted-save recovery in %s and retries only the read-back instead of repeating PUT', async (locale, message) => {
    setLocale(locale)
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.get).mockRejectedValueOnce(new Error('confirmation network unavailable'))

    await draft.save()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(draft.saveNeedsConfirmation.value).toBe(true)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.settings.value?.probe.settings_revision).toBe(6)
    expect(draft.settings.value?.probe.state).toBe('not_started')
    expect(draft.settings.value?.probe.generation).toBeNull()
    expect(draft.dirty.value).toBe(true)
    expect(draft.error.value).toBe(message)
    expect(draft.error.value).not.toMatch(/revision|generation|confirmation network unavailable/i)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(api.post).toHaveBeenCalledTimes(1)

    await draft.save()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(3)
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(draft.saveNeedsConfirmation.value).toBe(false)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.dirty.value).toBe(false)
  })

  it.each([
    ['zh-CN', 'DNS 设置已被其他操作更改。草稿已保留，请读取服务器副本，比较并合并后再保存。'],
    ['en-US', 'DNS settings were changed elsewhere. Your draft is kept; read the server copy, compare and merge before saving.'],
  ] as const)('explains conflicts in %s, keeps the original revision on 409 and pauses writes until reload', async (locale, message) => {
    setLocale(locale)
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.put).mockRejectedValueOnce(
      Object.assign(new Error('revision mismatch'), { status: 409, name: 'ApiError' })
    )

    await draft.save()

    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.dirty.value).toBe(true)
    const conflictError = draft.error.value
    expect(conflictError).toBe(message)
    expect(conflictError).not.toMatch(/revision|generation|409/i)
    draft.setString('listen', '127.0.0.1:8053')
    expect(draft.error.value).toBe(conflictError)
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.settings.value?.revision).toBe(5)
    await draft.save()
    expect(api.put).toHaveBeenCalledTimes(1)

    mockSettings = {
      ...mockSettings,
      revision: 6,
      raw_yaml: 'listen: 192.0.2.53:53\n',
      config: { listen: '192.0.2.53:53' },
    }
    vi.spyOn(window, 'confirm').mockReturnValueOnce(true)
    await draft.load(false)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.getString('listen')).toBe('192.0.2.53:53')
    expect(draft.saveConflict.value).toBe(false)
  })

  it('does not mark an unchanged visual/raw round trip dirty just because YAML was normalized', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    await draft.switchMode('raw')
    expect(draft.raw.value).toContain('extra_nested:')
    expect(draft.dirty.value).toBe(false)
    await draft.switchMode('visual')
    expect(draft.draft.value['extra_nested']).toEqual(mockSettings.config['extra_nested'])
    expect(draft.dirty.value).toBe(false)
  })

  it('preserves unparsed raw YAML and the last visual draft when validation rejects a switch', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    await draft.switchMode('raw')
    const visual = serializeDraftToYaml(draft.draft.value, draft.enabled.value)
    const invalidRaw = 'nameserver: [\n  unfinished'
    draft.onRawInput(invalidRaw)
    vi.mocked(api.post).mockRejectedValueOnce(new Error('DNS configuration must be valid YAML'))

    await draft.switchMode('visual')

    expect(draft.mode.value).toBe('raw')
    expect(draft.raw.value).toBe(invalidRaw)
    expect(draft.dirty.value).toBe(true)
    expect(serializeDraftToYaml(draft.draft.value, draft.enabled.value)).toBe(visual)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('retains draft and known revision when reload fails', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.spyOn(window, 'confirm').mockReturnValueOnce(true)
    vi.mocked(api.get).mockRejectedValueOnce(new Error('reload unavailable'))

    await draft.load(false)

    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.dirty.value).toBe(true)
    expect(draft.error.value).toContain('reload unavailable')
  })

  it.each([
    ['zh-CN', 'DNS 已保存，但随后又有更改。草稿已保留，请在下方比较并合并。'],
    ['en-US', 'DNS was saved, but the saved settings have since changed. Your draft is kept; compare and merge below.'],
  ] as const)('explains changed saved settings in %s without applying a different server revision', async (locale, message) => {
    setLocale(locale)
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.get).mockResolvedValueOnce(createMockSettings({
      revision: 7,
      config: { enable: true, listen: '192.0.2.53:53' },
    }))

    await draft.save()

    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.notice.value).toBe('')
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.dirty.value).toBe(true)
    expect(draft.error.value).toBe(message)
    expect(draft.error.value).not.toMatch(/revision|generation/i)
    const readbackError = draft.error.value
    await draft.save()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(api.post).toHaveBeenCalledTimes(1)
    draft.setString('listen', '127.0.0.1:8053')
    expect(draft.error.value).toBe(readbackError)
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.serverSnapshot.value?.revision).toBe(7)
    expect(draft.settings.value?.revision).toBe(6)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('keeps newer draft edits when confirming a previous write, then saves them against its actual revision', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.get).mockRejectedValueOnce(new Error('read-back failed'))
    await draft.save()

    const readbackError = draft.error.value
    expect(readbackError).toBe('DNS 保存已受理，暂时无法确认结果。草稿已保留，请点击“确认保存结果”，不要重复提交。')
    expect(readbackError).not.toContain('read-back failed')
    draft.setString('listen', '127.0.0.1:8053')
    expect(draft.error.value).toBe(readbackError)
    expect(draft.saveNeedsConfirmation.value).toBe(true)
    expect(api.put).toHaveBeenCalledTimes(1)
    await draft.save()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(draft.getString('listen')).toBe('127.0.0.1:8053')
    expect(draft.dirty.value).toBe(true)
    expect(draft.saveNeedsConfirmation.value).toBe(false)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.notice.value).toContain('之后的草稿修改仍未保存')
    draft.setString('listen', '127.0.0.1:9053')
    expect(draft.notice.value).toBe('')

    await draft.save()
    expect(api.put).toHaveBeenLastCalledWith('/api/v1/settings/dns', expect.objectContaining({
      expected_revision: 6,
      raw_yaml: expect.stringContaining('127.0.0.1:9053'),
    }))
    expect(draft.settings.value?.revision).toBe(7)
    expect(draft.dirty.value).toBe(false)
  })

  it('uses the server-normalized preview without mutating the source draft', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    const before = serializeDraftToYaml(draft.draft.value, draft.enabled.value)
    const normalized = 'enable: true\nlisten: 127.0.0.1:5353\n'
    vi.mocked(api.post).mockResolvedValueOnce({ raw_yaml: normalized, config: {} })

    await draft.preview()

    expect(draft.previewYaml.value).toBe(normalized)
    expect(serializeDraftToYaml(draft.draft.value, draft.enabled.value)).toBe(before)
    expect(draft.dirty.value).toBe(true)
  })

  it('initializes and loads settings from server, initially clean', async () => {
    const draft = useDnsDraft()
    expect(draft.settings.value).toBeNull()
    expect(draft.dirty.value).toBe(false)

    await draft.load(true)

    expect(draft.settings.value).not.toBeNull()
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.enabled.value).toBe(true)
    expect(draft.dirty.value).toBe(false)
    expect(draft.getBool('ipv6')).toBe(false)
    expect(draft.getString('enhanced-mode')).toBe('fake-ip')
    expect(draft.getString('cache-algorithm')).toBe('arc')
    expect(draft.getBool('prefer-h3')).toBe(false)
    expect(draft.getBool('direct-nameserver-follow-policy')).toBe(false)
  })

  it('merges independent changes from a server comparison without replacing local data, then CAS-saves the rebased draft', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    const localRevision = draft.draftRevision.value
    mockSettings = { ...mockSettings, revision: 6, config: { ...mockSettings.config, ipv6: true, extra_nested: { remote: { kept: [] } } } }
    mockSettings.raw_yaml = serializeDraftToYaml(mockSettings.config, true)
    await draft.compareServer()
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.getBool('ipv6')).toBe(false)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.draftRevision.value).toBe(localRevision)
    expect(draft.serverSnapshot.value?.revision).toBe(6)
    expect(draft.unresolvedConflicts.value).toBe(0)
    await draft.rebaseDraft()
    expect(api.put).not.toHaveBeenCalled()
    expect(draft.saveConflict.value).toBe(false)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.getBool('ipv6')).toBe(true)
    expect(draft.draft.value.extra_nested).toEqual({ remote: { kept: [] } })
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.dirty.value).toBe(true)
    expect(draft.notice.value).toBe('合并后的草稿已校验，尚未保存。请核对变更，再保存。')
    draft.setString('listen', '127.0.0.1:8053')
    expect(draft.notice.value).toBe('')
    expect(draft.settings.value?.revision).toBe(6)
    expect(api.put).not.toHaveBeenCalled()
    await draft.save()
    expect(api.put).toHaveBeenLastCalledWith('/api/v1/settings/dns', expect.objectContaining({ expected_revision: 6 }))
    expect(draft.settings.value?.revision).toBe(7)
    expect(draft.dirty.value).toBe(false)
  })

  it('requires explicit double-change choices, invalidates choices on edits, and preserves a rebased draft after another 409', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    draft.setYamlMappingText('extra_nested', 'local:\n  enabled: false\n')
    mockSettings = { ...mockSettings, revision: 6, config: { ...mockSettings.config, listen: '192.0.2.53:53', extra_nested: { remote: [] } } }
    await draft.compareServer()
    expect(draft.unresolvedConflicts.value).toBe(2)
    await draft.rebaseDraft()
    expect(api.post).not.toHaveBeenCalled()
    draft.chooseConflict('listen', 'local')
    draft.chooseConflict('extra_nested', 'server')
    expect(draft.canRebase.value).toBe(true)
    draft.setBool('ipv6', true)
    expect(draft.unresolvedConflicts.value).toBe(2)
    draft.chooseConflict('listen', 'local')
    draft.chooseConflict('extra_nested', 'server')
    await draft.rebaseDraft()
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.draft.value.extra_nested).toEqual({ remote: [] })
    vi.mocked(api.put).mockRejectedValueOnce(Object.assign(new Error('changed again'), { status: 409 }))
    await draft.save()
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    expect(draft.draft.value.extra_nested).toEqual({ remote: [] })
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.serverSnapshot.value).toBeNull()
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('preserves pending, invalid mapping and invalid raw inputs during server reads and blocks merging them away', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setPendingListInput('nameserver', 'https://pending.example/query#DIRECT')
    draft.setYamlMappingText('nameserver-policy', 'broken: [')
    await draft.compareServer()
    expect(draft.canRebase.value).toBe(false)
    await draft.rebaseDraft()
    expect(draft.pendingListInputs.value.nameserver).toContain('#DIRECT')
    expect(draft.invalidMappingInputs.value['nameserver-policy']).toBe('broken: [')
    expect(api.post).not.toHaveBeenCalled()
    draft.removeKey('nameserver-policy')
    draft.setPendingListInput('nameserver', '')
    await draft.switchMode('raw')
    draft.onRawInput('extension: [')
    const originalVisual = serializeDraftToYaml(draft.draft.value, draft.enabled.value)
    await draft.compareServer()
    expect(draft.localDocument.value.error).not.toBe('')
    expect(draft.canRebase.value).toBe(false)
    await draft.rebaseDraft()
    expect(draft.raw.value).toBe('extension: [')
    expect(serializeDraftToYaml(draft.draft.value, draft.enabled.value)).toBe(originalVisual)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('does not omit raw input rejected by server validation from a merge', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    await draft.switchMode('raw')
    const unsupported = 'extension: &x\n  same: true\ncopy: *x\n'
    draft.onRawInput(unsupported)
    await draft.compareServer()
    vi.mocked(api.post).mockRejectedValueOnce(new Error('DNS YAML aliases are not supported'))
    await draft.rebaseDraft()
    expect(draft.raw.value).toBe(unsupported)
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.error.value).toContain('aliases are not supported')
    expect(api.put).not.toHaveBeenCalled()
  })

  it('invalidates late compare/rebase responses when disposed or when the local draft changes', async () => {
    const scope = effectScope()
    const draft = scope.run(() => useDnsDraft())!
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    await draft.compareServer()
    let finish!: (value: any) => void
    vi.mocked(api.post).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const rebasing = draft.rebaseDraft()
    draft.setPendingListInput('nameserver', 'system')
    finish({ raw_yaml: 'enable: true', config: { enable: true } })
    await rebasing
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.pendingListInputs.value.nameserver).toBe('system')
    expect(draft.getString('listen')).toBe('127.0.0.1:5353')
    vi.mocked(api.get).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const comparing = draft.compareServer()
    scope.stop()
    finish(createMockSettings({ revision: 99 }))
    await comparing
    expect(draft.serverSnapshot.value?.revision).toBe(5)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps late local edits while reading a comparison and clears choices when a fresh server copy arrives', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    mockSettings = { ...mockSettings, revision: 6, config: { ...mockSettings.config, listen: '192.0.2.53:53' } }
    await draft.compareServer()
    draft.chooseConflict('listen', 'local')
    expect(draft.unresolvedConflicts.value).toBe(0)
    let finish!: (value: any) => void
    vi.mocked(api.get).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const comparing = draft.compareServer()
    draft.setString('listen', '127.0.0.1:8053')
    finish({ ...mockSettings, revision: 7 })
    await comparing
    expect(draft.getString('listen')).toBe('127.0.0.1:8053')
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.serverSnapshot.value?.revision).toBe(7)
    expect(draft.unresolvedConflicts.value).toBe(1)
    expect(draft.conflictChoices.value).toEqual({})
  })

  it('retains original snapshots and choices when merged configuration validation fails', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    mockSettings = { ...mockSettings, revision: 6, config: { ...mockSettings.config, listen: '192.0.2.53:53' } }
    await draft.compareServer()
    draft.chooseConflict('listen', 'local')
    const local = { ...draft.draft.value }
    vi.mocked(api.post).mockResolvedValueOnce({ raw_yaml: serializeDraftToYaml(local, true), config: local })
      .mockRejectedValueOnce(new Error('merge validation unavailable'))
    await draft.rebaseDraft()
    expect(draft.settings.value?.revision).toBe(5)
    expect(draft.serverSnapshot.value?.revision).toBe(6)
    expect(draft.conflictChoices.value.listen).toBe('local')
    expect(draft.draft.value).toEqual(local)
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.error.value).toContain('merge validation unavailable')
    expect(api.put).not.toHaveBeenCalled()
  })

  it('comparison while a save is unconfirmed performs GET-only confirmation and enters a recoverable conflict if content changed', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    vi.mocked(api.get).mockRejectedValueOnce(new Error('read-back unavailable'))
    await draft.save()
    expect(draft.saveNeedsConfirmation.value).toBe(true)
    mockSettings = { ...mockSettings, revision: 7, config: { ...mockSettings.config, ipv6: true } }
    mockSettings.raw_yaml = serializeDraftToYaml(mockSettings.config, true)
    await draft.compareServer()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(draft.saveNeedsConfirmation.value).toBe(false)
    expect(draft.saveConflict.value).toBe(true)
    expect(draft.serverSnapshot.value?.revision).toBe(7)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.getBool('ipv6')).toBe(false)
    await draft.rebaseDraft()
    expect(draft.settings.value?.revision).toBe(7)
    expect(draft.getBool('ipv6')).toBe(true)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('retains the previous server comparison and local inputs when refreshing the comparison fails', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    await draft.compareServer()
    draft.setPendingListInput('fallback', 'system')
    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'))
    await draft.compareServer()
    expect(draft.serverSnapshot.value?.revision).toBe(5)
    expect(draft.pendingListInputs.value.fallback).toBe('system')
    expect(draft.error.value).toContain('offline')
    expect(draft.saveConflict.value).toBe(true)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('preserves exact resolver order/parameters and distinguishes explicit empty from unset through preview and save', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    const uri = 'https://resolver.example/dns-query#DIRECT&ecs=192.0.2.1/24&h3=true'
    draft.setList('proxy-server-nameserver', ['system', uri])
    draft.moveListItem('proxy-server-nameserver', 1, -1)
    expect(draft.getList('proxy-server-nameserver')).toEqual([uri, 'system'])
    draft.removeListItem('fallback', 0)
    expect(draft.draft.value.fallback).toEqual([])
    draft.setListText('direct-nameserver', '')
    expect(draft.draft.value['direct-nameserver']).toEqual([])
    draft.removeKey('default-nameserver')
    draft.setBool('ipv6', false)
    await draft.preview()
    const preview = yaml.load(draft.previewYaml.value) as Record<string, unknown>
    expect(preview['proxy-server-nameserver']).toEqual([uri, 'system'])
    expect(preview.fallback).toEqual([])
    expect(preview).not.toHaveProperty('default-nameserver')
    await draft.save()
    expect(draft.settings.value?.config['proxy-server-nameserver']).toEqual([uri, 'system'])
    expect(draft.settings.value?.config.fallback).toEqual([])
    expect(draft.settings.value?.config.ipv6).toBe(false)
    expect(draft.settings.value?.config).not.toHaveProperty('default-nameserver')
    expect(draft.dirty.value).toBe(false)
  })

  it('supports list item operations: add individual, remove individual, paste multiline, and setListText', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // Initial state: ['1.1.1.1', '8.8.8.8']
    expect(draft.getList('nameserver')).toEqual(['1.1.1.1', '8.8.8.8'])

    // 1. Add single item
    draft.addListItem('nameserver', '9.9.9.9')
    expect(draft.getList('nameserver')).toEqual(['1.1.1.1', '8.8.8.8', '9.9.9.9'])
    expect(draft.dirty.value).toBe(true)

    // 2. Remove individual item by index (e.g. index 1: '8.8.8.8')
    draft.removeListItem('nameserver', 1)
    expect(draft.getList('nameserver')).toEqual(['1.1.1.1', '9.9.9.9'])

    // 3. Paste multiline text into list
    draft.pasteListItems('nameserver', '1.0.0.1\n\n  223.5.5.5  \n')
    expect(draft.getList('nameserver')).toEqual(['1.1.1.1', '9.9.9.9', '1.0.0.1', '223.5.5.5'])

    // 4. Batch edit via setListText
    draft.setListText('nameserver', '114.114.114.114\n119.29.29.29')
    expect(draft.getList('nameserver')).toEqual(['114.114.114.114', '119.29.29.29'])
    expect(draft.getListText('nameserver')).toBe('114.114.114.114\n119.29.29.29')

    // Reset back to baseline
    draft.setList('nameserver', ['1.1.1.1', '8.8.8.8'])
    expect(draft.dirty.value).toBe(false)
  })

  it('tracks dirty states across scalar, list, YAML mapping, raw and outer enabled toggles', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    expect(draft.dirty.value).toBe(false)

    // 1. Scalar change
    draft.setString('listen', '127.0.0.1:5353')
    expect(draft.dirty.value).toBe(true)
    draft.setString('listen', '0.0.0.0:1053')
    expect(draft.dirty.value).toBe(false)

    // 2. Boolean change
    draft.setBool('ipv6', true)
    expect(draft.dirty.value).toBe(true)
    draft.setBool('ipv6', false)
    expect(draft.dirty.value).toBe(false)

    // 3. List change
    draft.setListText('nameserver', '9.9.9.9')
    expect(draft.dirty.value).toBe(true)
    draft.setListText('nameserver', '1.1.1.1\n8.8.8.8')
    expect(draft.dirty.value).toBe(false)

    // 4. YAML mapping change
    draft.setYamlMappingText('nameserver-policy', 'geosite:cn: 119.29.29.29')
    expect(draft.dirty.value).toBe(true)
    draft.setYamlMappingText('nameserver-policy', 'geosite:cn: 223.5.5.5')
    expect(draft.dirty.value).toBe(false)

    // 5. Outer enabled toggle
    draft.enabled.value = false
    expect(draft.dirty.value).toBe(true)
    draft.enabled.value = true
    expect(draft.dirty.value).toBe(false)

    // 6. Raw mode change
    await draft.switchMode('raw')
    draft.onRawInput('different raw yaml')
    expect(draft.dirty.value).toBe(true)
  })

  it('preserves all known keys and custom unknown nested keys in draft with zero loss', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // Verify presence of unknown nested keys and new advanced keys in initial draft
    expect(draft.draft.value['custom_extension']).toBe('preserve-me')
    expect((draft.draft.value['extra_nested'] as any)?.deep?.key).toBe(42)
    expect(draft.draft.value['prefer-h3']).toBe(false)
    expect(draft.draft.value['direct-nameserver-follow-policy']).toBe(false)
    expect(draft.draft.value['proxy-server-nameserver-policy']).toEqual({ 'domain:proxy.lan': '1.0.0.1' })

    // Mutate one of the standard keys
    draft.setListText('nameserver', '1.1.1.1\n1.0.0.1')

    // Confirm custom keys and all other fields were not discarded
    expect(draft.draft.value['custom_extension']).toBe('preserve-me')
    expect((draft.draft.value['extra_nested'] as any)?.deep?.key).toBe(42)
    expect((draft.draft.value['extra_nested'] as any)?.arr).toEqual([1, 2, 3])
    expect(draft.draft.value['cache-algorithm']).toBe('arc')
    expect(draft.draft.value['use-hosts']).toBe(true)
    expect(draft.draft.value['proxy-server-nameserver-policy']).toEqual({ 'domain:proxy.lan': '1.0.0.1' })

    // Serialization to YAML retains custom nested keys
    const serialized = serializeDraftToYaml(draft.draft.value, draft.enabled.value)
    expect(serialized).toContain('custom_extension: preserve-me')
    expect(serialized).toContain('extra_nested:')
  })

  it('handles natural YAML mapping in advanced fields: preserves text, blocks save/switch/preview on invalid YAML', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // 1. Invalid YAML syntax
    const ok = draft.setYamlMappingText('nameserver-policy', 'invalid: [ yaml unclosed')
    expect(ok).toBe(false)
    expect(draft.fieldErrors.value['nameserver-policy']).toContain('YAML 格式无效')
    expect(draft.hasValidationErrors.value).toBe(true)
    expect(draft.getYamlMappingText('nameserver-policy')).toBe('invalid: [ yaml unclosed')
    // draft object itself should NOT contain the invalid input
    expect(draft.draft.value['nameserver-policy']).toEqual({ 'geosite:cn': '223.5.5.5' })

    // Save should be blocked
    await draft.save()
    expect(draft.error.value).toContain('请先修正字段格式错误')
    expect(api.put).not.toHaveBeenCalled()

    // Mode switch should be blocked
    await draft.switchMode('raw')
    expect(draft.error.value).toContain('请先修正字段格式错误')
    expect(draft.mode.value).toBe('visual')

    // Preview should be blocked
    await draft.preview()
    expect(draft.error.value).toContain('请先修正字段格式错误')
    expect(draft.previewYaml.value).toBe('')

    // 2. Duplicate keys rejection in YAML mapping
    const dupOk = draft.setYamlMappingText('nameserver-policy', 'key: 1\nkey: 2')
    expect(dupOk).toBe(false)
    expect(draft.fieldErrors.value['nameserver-policy']).toBeDefined()

    // 3. Fix YAML with natural mapping
    const fixed = draft.setYamlMappingText('nameserver-policy', 'geosite:google:\n  - 8.8.8.8\n  - 8.8.4.4')
    expect(fixed).toBe(true)
    expect(draft.fieldErrors.value['nameserver-policy']).toBeUndefined()
    expect(draft.hasValidationErrors.value).toBe(false)
    expect(draft.draft.value['nameserver-policy']).toEqual({
      'geosite:google': ['8.8.8.8', '8.8.4.4'],
    })
  })

  it('keeps date-like values in a mapping as scalar text rather than serializing them to empty objects', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    expect(draft.setYamlMappingText('fallback-filter', 'observed: 2026-11-25')).toBe(true)
    expect(draft.draft.value['fallback-filter']).toEqual({ observed: '2026-11-25' })
    expect(serializeDraftToYaml(draft.draft.value, true)).toContain('2026-11-25')
    expect(draft.getYamlMappingText('fallback-filter')).not.toContain('{}')
  })

  it('retains recursive YAML as invalid input rather than storing a draft that cannot be serialized', async () => {
    const draft = useDnsDraft()
    await draft.load(true)
    const previous = draft.getYamlMappingText('nameserver-policy')
    const recursive = 'recursive: &cycle\n  next: *cycle'

    expect(draft.setYamlMappingText('nameserver-policy', recursive)).toBe(false)
    expect(draft.getYamlMappingText('nameserver-policy')).toBe(recursive)
    expect(draft.hasValidationErrors.value).toBe(true)
    expect(draft.draft.value['nameserver-policy']).toEqual(yaml.load(previous))
    await draft.preview()
    expect(api.post).not.toHaveBeenCalled()
    expect(draft.previewing.value).toBe(false)
  })

  it('rejects YAML non-mapping inputs: array, null, scalar strings/numbers', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // 1. empty array []
    expect(draft.setYamlMappingText('nameserver-policy', '[]')).toBe(false)
    expect(draft.fieldErrors.value['nameserver-policy']).toContain('必须是有效 YAML 键值映射')
    expect(draft.getYamlMappingText('nameserver-policy')).toBe('[]')

    // 2. YAML list sequence
    expect(draft.setYamlMappingText('nameserver-policy', '- item1\n- item2')).toBe(false)
    expect(draft.fieldErrors.value['nameserver-policy']).toContain('必须是有效 YAML 键值映射')

    // 3. scalar number
    expect(draft.setYamlMappingText('nameserver-policy', '12345')).toBe(false)

    // 4. scalar string
    expect(draft.setYamlMappingText('nameserver-policy', 'plain-scalar-string')).toBe(false)

    // 5. valid natural mapping recovers
    expect(draft.setYamlMappingText('nameserver-policy', 'domain:example.com: 1.1.1.1')).toBe(true)
    expect(draft.hasValidationErrors.value).toBe(false)
    expect(draft.draft.value['nameserver-policy']).toEqual({ 'domain:example.com': '1.1.1.1' })
  })

  it('supports explicit removeKey(key) for scalars, booleans, lists, and YAML mappings', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // Scalar deletion
    draft.removeKey('enhanced-mode')
    expect(draft.hasKey('enhanced-mode')).toBe(false)
    expect(draft.getString('enhanced-mode')).toBe('')

    // Boolean deletion (allows distinguishing undefined vs false)
    draft.removeKey('ipv6')
    expect(draft.hasKey('ipv6')).toBe(false)
    expect(draft.getBool('ipv6', false)).toBe(false)

    // List deletion
    draft.removeKey('nameserver')
    expect(draft.hasKey('nameserver')).toBe(false)
    expect('nameserver' in draft.draft.value).toBe(false)

    // YAML mapping deletion
    draft.removeKey('proxy-server-nameserver-policy')
    expect(draft.hasKey('proxy-server-nameserver-policy')).toBe(false)
    expect(draft.getYamlMappingText('proxy-server-nameserver-policy')).toBe('')

    // Custom extension deletion
    draft.removeKey('custom_extension')
    expect(draft.hasKey('custom_extension')).toBe(false)

    expect(draft.dirty.value).toBe(true)
  })

  it('clears invalid YAML errors when removeKey is invoked on an erroneous field', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    draft.setYamlMappingText('fallback-filter', 'invalid: [ unclosed')
    expect(draft.hasValidationErrors.value).toBe(true)
    expect(draft.fieldErrors.value['fallback-filter']).toBeDefined()

    draft.removeKey('fallback-filter')
    expect(draft.hasValidationErrors.value).toBe(false)
    expect(draft.fieldErrors.value['fallback-filter']).toBeUndefined()
    expect(draft.getYamlMappingText('fallback-filter')).toBe('')
    expect('fallback-filter' in draft.draft.value).toBe(false)
  })

  it('tracks preview freshness: current when generated, stale when draft is modified', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    expect(draft.previewYaml.value).toBe('')
    expect(draft.isPreviewStale.value).toBe(false)

    // Generate preview
    await draft.preview()
    expect(draft.previewYaml.value).toContain('1.1.1.1')
    expect(draft.isPreviewStale.value).toBe(false)

    // Modify a field -> preview becomes stale (NOT immediately deleted, labeled stale)
    draft.setString('listen', '0.0.0.0:5353')
    expect(draft.isPreviewStale.value).toBe(true)
    expect(draft.previewYaml.value).toContain('1.1.1.1')

    // Regenerate preview -> fresh again
    await draft.preview()
    expect(draft.isPreviewStale.value).toBe(false)

    // Toggle enabled -> preview becomes stale
    draft.enabled.value = false
    expect(draft.isPreviewStale.value).toBe(true)
  })

  it('discards stale preview response when draft changes while request is in flight', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    let resolveValidate: (val: any) => void
    vi.mocked(api.post).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveValidate = resolve
        })
    )

    const previewPromise = draft.preview()
    expect(draft.previewing.value).toBe(true)

    // User modifies draft while validate request is still in flight
    draft.setString('listen', '127.0.0.1:53')

    resolveValidate!({
      raw_yaml: 'stale_preview_yaml: true',
      config: { listen: 'stale' },
      probe: probeFixture({ source: 'draft', settings_revision: 0, state: 'unsupported' }),
    })
    await previewPromise

    // Neither YAML nor capability evidence may survive a stale response.
    expect(draft.previewYaml.value).toBe('')
    expect(draft.previewProbe.value).toBeNull()
    expect(draft.previewing.value).toBe(false)
  })

  it('performs atomic save: validates, sends expected_revision PUT, then GET confirms and resets dirty', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    draft.setString('listen', '0.0.0.0:5353')
    expect(draft.dirty.value).toBe(true)

    await draft.save()

    expect(api.post).toHaveBeenCalledWith('/api/v1/settings/dns/validate', expect.any(Object))
    expect(api.put).toHaveBeenCalledWith(
      '/api/v1/settings/dns',
      expect.objectContaining({
        enabled: true,
        expected_revision: 5,
        raw_yaml: expect.stringContaining('0.0.0.0:5353'),
      })
    )
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(draft.settings.value?.revision).toBe(6)
    expect(draft.dirty.value).toBe(false)
    expect(draft.notice.value).toContain('已保存')
  })

  it.each<[string, (draft: ReturnType<typeof useDnsDraft>) => void]>([
    ['raw YAML', (draft) => draft.onRawInput('nameserver: [\n  unfinished')],
    ['visual field', (draft) => draft.setString('listen', '127.0.0.1:8053')],
    ['enabled toggle', (draft) => { draft.enabled.value = !draft.enabled.value }],
    ['pending entry', (draft) => draft.setPendingListInput('nameserver', 'system')],
    ['invalid mapping', (draft) => { draft.setYamlMappingText('nameserver-policy', 'invalid: [') }],
  ])('invalidates the saved receipt on a new %s edit without another write', async (kind, edit) => {
    const draft = useDnsDraft()
    await draft.load(true)
    draft.setString('listen', '127.0.0.1:5353')
    if (kind === 'raw YAML') await draft.switchMode('raw')
    await draft.save()

    expect(draft.notice.value).toContain('已保存')
    expect(draft.dirty.value).toBe(false)
    const saved = structuredClone(mockSettings)
    const validationCalls = vi.mocked(api.post).mock.calls.length

    edit(draft)

    expect(draft.notice.value).toBe('')
    expect(draft.dirty.value).toBe(true)
    expect(draft.settings.value).toEqual(saved)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.post).toHaveBeenCalledTimes(validationCalls)
  })

  it('retains dirty draft and sets error on 409 revision conflict', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    draft.setString('listen', '0.0.0.0:8053')
    vi.mocked(api.put).mockRejectedValueOnce(
      Object.assign(new Error('revision mismatch'), { status: 409, name: 'ApiError' })
    )

    await draft.save()

    expect(draft.error.value).toContain('DNS 设置已被其他操作更改')
    expect(draft.error.value).toContain('草稿已保留')
    expect(draft.error.value).toContain('比较并合并后再保存')
    expect(draft.getString('listen')).toBe('0.0.0.0:8053')
    expect(draft.dirty.value).toBe(true)
  })

  it('retains dirty draft and sets error on 422 validation failure', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    draft.setString('listen', 'invalid:port:spec')
    vi.mocked(api.put).mockRejectedValueOnce(
      Object.assign(new Error('port out of range'), { status: 422, name: 'ApiError' })
    )

    await draft.save()

    expect(draft.error.value).toContain('port out of range')
    expect(draft.getString('listen')).toBe('invalid:port:spec')
    expect(draft.dirty.value).toBe(true)
  })

  it('outer enabled toggle is authoritative: passing enabled=false overrides inner enable:true in PUT', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    // Draft currently has enable: true
    expect(draft.enabled.value).toBe(true)

    // Toggle outer enabled to false
    draft.enabled.value = false
    expect(draft.dirty.value).toBe(true)

    await draft.save()

    expect(api.post).toHaveBeenCalledWith(
      '/api/v1/settings/dns/validate',
      expect.objectContaining({ enabled: false })
    )
    expect(api.put).toHaveBeenCalledWith(
      '/api/v1/settings/dns',
      expect.objectContaining({ enabled: false })
    )
  })

  it('guards against discarding dirty draft during reload if user cancels', async () => {
    const draft = useDnsDraft()
    await draft.load(true)

    draft.setString('listen', '127.0.0.1:9053')
    expect(draft.dirty.value).toBe(true)

    const confirmSpy = vi.spyOn(window, 'confirm')
    confirmSpy.mockReturnValueOnce(false)

    await draft.load(false)

    expect(confirmSpy).toHaveBeenCalledWith(expect.stringContaining('放弃未保存的 DNS 草稿'))
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(draft.getString('listen')).toBe('127.0.0.1:9053')

    // When user confirms, load proceeds
    confirmSpy.mockReturnValueOnce(true)
    await draft.load(false)
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(draft.getString('listen')).toBe('0.0.0.0:1053')
    expect(draft.dirty.value).toBe(false)
  })
})
