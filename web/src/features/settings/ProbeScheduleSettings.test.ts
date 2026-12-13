// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import ProbeScheduleSettings from './ProbeScheduleSettings.vue'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import type { ProbeKind, ProbeSchedule } from '../probes/probeTypes'

const kinds: ProbeKind[] = ['baseline', 'geo', 'streaming', 'ai', 'speed', 'ip_risk']
const defaults = () => Object.fromEntries(kinds.map(kind => [kind, 86400])) as Record<ProbeKind, number>
const flush = async () => {
  await nextTick()
  await new Promise(resolve => setTimeout(resolve, 10))
  await nextTick()
}

describe('ProbeScheduleSettings independent kind intervals', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp>
  let server: ProbeSchedule
  const find = <T extends HTMLElement>(id: string) => root.querySelector(`[data-testid="${id}"]`) as T
  const edit = (kind: ProbeKind, value: string) => {
    const input = find<HTMLInputElement>(`probe-cycle-${kind}`)
    input.value = value
    input.dispatchEvent(new Event('input'))
  }
  const save = () => find<HTMLButtonElement>('save-probe-schedule-btn').click()
  const mount = () => {
    app = createApp({ render: () => h(ProbeScheduleSettings) })
    app.mount(root)
  }

  beforeEach(() => {
    vi.restoreAllMocks()
    toastStore.clear()
    root = document.createElement('div')
    document.body.append(root)
    server = { enabled: false, kind_intervals_seconds: defaults(), kinds: ['baseline'], next_due_at: null, generation: 0, updated_at: '2026-12-02T10:00:00Z' }
    vi.spyOn(api, 'get').mockImplementation(async () => structuredClone(server))
    vi.spyOn(api, 'put').mockImplementation(async (path: string, body?: any) => {
      if (path !== '/api/v1/probes/schedule') throw new Error('unexpected endpoint')
      server = { ...server, ...body, generation: server.generation + 1 }
      return structuredClone(server)
    })
    mount()
  })

  afterEach(() => {
    app.unmount()
    root.remove()
    vi.restoreAllMocks()
  })

  it('loads six one-day defaults, including unselected kinds', async () => {
    await flush()
    expect(api.get).toHaveBeenCalledWith('/api/v1/probes/schedule')
    expect(find<HTMLInputElement>('probe-schedule-toggle').checked).toBe(false)
    for (const kind of kinds) expect(find<HTMLInputElement>(`probe-cycle-${kind}`).value).toBe('86400')
    expect(find<HTMLInputElement>('probe-kind-checkbox-baseline').checked).toBe(true)
    expect(find<HTMLInputElement>('probe-kind-checkbox-ai').checked).toBe(false)
  })

  it('saves two-day/one-day intervals independently and restores them after reopening', async () => {
    await flush()
    const toggle = find<HTMLInputElement>('probe-schedule-toggle')
    toggle.checked = true
    toggle.dispatchEvent(new Event('change'))
    edit('baseline', '172800')
    find<HTMLInputElement>('probe-kind-checkbox-ai').click()
    await flush()
    save()
    await flush()
    expect(api.put).toHaveBeenCalledWith('/api/v1/probes/schedule', {
      enabled: true,
      kind_intervals_seconds: { ...defaults(), baseline: 172800 },
      kinds: ['baseline', 'ai'],
    })
    app.unmount()
    mount()
    await flush()
    expect(find<HTMLInputElement>('probe-schedule-toggle').checked).toBe(true)
    expect(find<HTMLInputElement>('probe-cycle-baseline').value).toBe('172800')
    expect(find<HTMLInputElement>('probe-cycle-ai').value).toBe('86400')
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(true)
  })

  it.each(['0', '59', '604801', '60.5', ''])('rejects invalid interval %s without writing', async value => {
    await flush()
    edit('ip_risk', value)
    save()
    await flush()
    expect(api.put).not.toHaveBeenCalled()
    expect(find('probe-schedule-error').textContent).toContain('60 到 604800 秒')
  })

  it('prevents deselecting all kinds', async () => {
    await flush()
    find<HTMLInputElement>('probe-kind-checkbox-baseline').click()
    await flush()
    expect(find<HTMLInputElement>('probe-kind-checkbox-baseline').checked).toBe(true)
    expect(find('probe-schedule-error').textContent).toContain('必须至少保留一个检测项目')
  })

  it('keeps drafts and shows the server save error', async () => {
    await flush()
    edit('speed', '172800')
    vi.spyOn(api, 'put').mockRejectedValueOnce(new Error('Schedule update conflict on server'))
    save()
    await flush()
    expect(find('probe-schedule-error').textContent).toContain('Schedule update conflict on server')
    expect(find<HTMLInputElement>('probe-cycle-speed').value).toBe('172800')
  })
})
