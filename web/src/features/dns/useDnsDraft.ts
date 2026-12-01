import { computed, getCurrentScope, onScopeDispose, ref, watch } from 'vue'
import yaml from 'js-yaml'
import { api } from '../../api/client'
import { uiText } from '../../locales/redesign'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import type { DnsSettings, ProbeDNSStatus, ValidatedDns } from './dnsTypes'
import { displayText } from '../../utils/displayNames'

import { cloneValue, deepEqual, effectiveConfig, parseLocalDocument, compareDns, mergeDns, type DnsChoice } from './dnsWorkspace'

function isPlainObject(val: unknown): val is Record<string, unknown> {
  return typeof val === 'object' && val !== null && !Array.isArray(val)
}

export function serializeDraftToYaml(draftObj: Record<string, unknown>, enabledVal: boolean): string {
  const clone = cloneValue(draftObj)
  clone.enable = enabledVal
  return yaml.dump(clone, { indent: 2, lineWidth: -1, noRefs: true, sortKeys: false })
}

export type UseDnsDraftReturn = ReturnType<typeof useDnsDraft>

export function useDnsDraft() {
  const settings = ref<DnsSettings | null>(null)
  const enabled = ref(false)
  const raw = ref('')
  const rawBaseline = ref('')
  const draft = ref<Record<string, unknown>>({})
  const mode = ref<'visual' | 'raw'>('visual')

  const loading = ref(false)
  const saving = ref(false)
  const pendingSave = ref<{ settings: DnsSettings; draftRevision: number } | null>(null)
  const saveNeedsConfirmation = computed(() => pendingSave.value !== null)
  const saveConflict = ref(false)
  const serverSnapshot = ref<DnsSettings | null>(null)
  const conflictChoices = ref<Record<string, DnsChoice>>({})
  const comparing = ref(false)
  const rebasing = ref(false)
  const validating = ref(false)
  const previewing = ref(false)
  const busy = computed(() => loading.value || saving.value || validating.value || previewing.value || comparing.value || rebasing.value)

  const previewYaml = ref('')
  const previewProbe = ref<ProbeDNSStatus | null>(null)
  const previewDraftRevision = ref(-1)
  const error = ref('')
  const notice = ref('')

  const fieldErrors = ref<Record<string, string>>({})
  const invalidMappingInputs = ref<Record<string, string>>({})
  const pendingListInputs = ref<Record<string, string>>({})
  const hasPendingListInputs = computed(() => Object.values(pendingListInputs.value).some((text) => text.trim()))
  const hasValidationErrors = computed(() => Object.keys(fieldErrors.value).length > 0)

  // Monotonic counters to invalidate stale async responses and track edits
  const draftRevision = ref(0)
  const generation = ref(0)

  let applying = false
  let disposed = false
  let previewRequest = 0

  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
      generation.value++
      previewRequest++
    })
  }

  const isPreviewStale = computed(() => {
    return Boolean(previewYaml.value) && previewDraftRevision.value !== draftRevision.value
  })

  // Direct v-model changes to enabled bump draftRevision
  watch(
    enabled,
    () => {
      if (applying) return
      draftRevision.value++
    },
    { flush: 'sync' }
  )

  const visualDirty = computed(() => {
    if (!settings.value) return false
    if (hasValidationErrors.value || Object.keys(invalidMappingInputs.value).length > 0) return true
    if (enabled.value !== settings.value.enabled) return true
    return !deepEqual(draft.value, settings.value.config || {})
  })

  const contentDirty = computed(() => {
    if (!settings.value) return false
    if (saveNeedsConfirmation.value || saveConflict.value) return true
    if (enabled.value !== settings.value.enabled) return true
    if (mode.value === 'visual') {
      return visualDirty.value
    }
    return raw.value !== rawBaseline.value
  })

  // Quick-entry text is not configuration until explicitly added, but still needs loss protection.
  const dirty = computed(() => contentDirty.value || hasPendingListInputs.value)

  const localDocument = computed(() => {
    try {
      return { config: mode.value === 'raw' ? parseLocalDocument(raw.value, enabled.value) : effectiveConfig(draft.value, enabled.value), error: '' }
    } catch (e) {
      return { config: null, error: displayText(e instanceof Error ? e.message : String(e)) }
    }
  })
  const draftChanges = computed(() => settings.value && localDocument.value.config
    ? compareDns(effectiveConfig(settings.value.config, settings.value.enabled), localDocument.value.config) : [])
  const conflictChanges = computed(() => settings.value && serverSnapshot.value && localDocument.value.config
    ? compareDns(effectiveConfig(settings.value.config, settings.value.enabled), localDocument.value.config, effectiveConfig(serverSnapshot.value.config, serverSnapshot.value.enabled)) : [])
  const unresolvedConflicts = computed(() => conflictChanges.value.filter(change => change.kind === 'conflict' && !Object.hasOwn(conflictChoices.value, change.key)).length)
  const canRebase = computed(() => Boolean(serverSnapshot.value && localDocument.value.config) && !hasPendingListInputs.value && !hasValidationErrors.value && unresolvedConflicts.value === 0)

  // Choices and completion notices describe the draft version that produced them.
  // Keep operation errors and pending save/conflict recovery until explicitly resolved.
  watch(draftRevision, () => {
    conflictChoices.value = {}
    notice.value = ''
  }, { flush: 'sync' })

  function chooseConflict(key: string, choice: DnsChoice) {
    if (busy.value || !conflictChanges.value.some(change => change.key === key && change.kind === 'conflict')) return
    conflictChoices.value = { ...conflictChoices.value, [key]: choice }
  }

  // Hook unsaved changes to browser beforeunload and router leave guards
  const { confirmDiscard } = useUnsavedChanges(
    dirty,
    () => uiText('放弃未保存的 DNS 草稿（包括尚未添加的条目）？', 'Discard unsaved DNS draft, including entries not yet added?')
  )

  function cleanupFieldError(clearedKey?: string) {
    if (clearedKey && fieldErrors.value[clearedKey]) {
      delete fieldErrors.value[clearedKey]
    }
    const remainingKeys = Object.keys(fieldErrors.value)
    if (remainingKeys.length === 0) {
      if (
        error.value.includes('YAML') ||
        error.value.includes('请先修正字段格式错误') ||
        error.value.includes('correct field format errors')
      ) {
        error.value = ''
      }
    } else {
      const nextKey = remainingKeys[0]
      error.value = fieldErrors.value[nextKey]
    }
  }

  function apply(settingsValue: DnsSettings) {
    applying = true
    try {
      settings.value = cloneValue(settingsValue)
      enabled.value = settingsValue.enabled
      raw.value = settingsValue.raw_yaml || serializeDraftToYaml(settingsValue.config || {}, settingsValue.enabled)
      rawBaseline.value = raw.value
      draft.value = cloneValue(settingsValue.config || {})
      pendingSave.value = null
      saveConflict.value = false
      serverSnapshot.value = null
      conflictChoices.value = {}
      fieldErrors.value = {}
      invalidMappingInputs.value = {}
      pendingListInputs.value = {}
      error.value = ''
      previewYaml.value = ''
      previewProbe.value = null
      previewDraftRevision.value = -1
      draftRevision.value++
    } finally {
      applying = false
    }
  }

  function getList(key: string): string[] {
    const val = draft.value[key]
    if (Array.isArray(val)) {
      return val.map(String)
    }
    return []
  }

  function setList(key: string, items: string[]) {
    draftRevision.value++
    draft.value = { ...draft.value, [key]: items.map((s) => s.trim()).filter((s) => s.length > 0) }
  }

  function addListItem(key: string, item: string) {
    const trimmed = item.trim()
    if (!trimmed) return
    draftRevision.value++
    const existing = getList(key)
    const newLines = trimmed
      .split('\n')
      .map((s) => s.trim())
      .filter((s) => s.length > 0)
    draft.value = { ...draft.value, [key]: [...existing, ...newLines] }
  }

  function removeListItem(key: string, index: number) {
    const existing = getList(key)
    if (index < 0 || index >= existing.length) return
    draftRevision.value++
    const next = existing.filter((_, i) => i !== index)
    // Removing the final row means an explicit empty list; Reset removes the key.
    draft.value = { ...draft.value, [key]: next }
  }

  function moveListItem(key: string, index: number, direction: -1 | 1) {
    const items = getList(key)
    const destination = index + direction
    if (index < 0 || index >= items.length || destination < 0 || destination >= items.length) return
    ;[items[index], items[destination]] = [items[destination], items[index]]
    draftRevision.value++
    draft.value = { ...draft.value, [key]: items }
  }

  function pasteListItems(key: string, multilineText: string) {
    const lines = multilineText
      .split('\n')
      .map((s) => s.trim())
      .filter((s) => s.length > 0)
    if (lines.length === 0) return
    draftRevision.value++
    const existing = getList(key)
    draft.value = { ...draft.value, [key]: [...existing, ...lines] }
  }

  function getListText(key: string): string {
    const val = draft.value[key]
    if (Array.isArray(val)) {
      return val.join('\n')
    }
    return ''
  }

  function setListText(key: string, text: string) {
    draftRevision.value++
    const trimmed = text.trim()
    if (trimmed.startsWith('[') && trimmed.endsWith(']')) {
      try {
        const parsed = JSON.parse(trimmed)
        if (Array.isArray(parsed)) {
          draft.value = { ...draft.value, [key]: parsed.map(String) }
          return
        }
      } catch {
        // Fall through to newline split
      }
    }
    const lines = text
      .split('\n')
      .map((s) => s.trim())
      .filter((s) => s.length > 0)
    draft.value = { ...draft.value, [key]: lines }
  }

  function getYamlMappingText(key: string): string {
    if (invalidMappingInputs.value[key] !== undefined) {
      return invalidMappingInputs.value[key]
    }
    const val = draft.value[key]
    if (val === undefined || val === null) {
      return ''
    }
    try {
      return yaml.dump(val, { indent: 2, lineWidth: -1, noRefs: true, sortKeys: false }).trimEnd()
    } catch {
      return ''
    }
  }

  function setYamlMappingText(key: string, rawVal: string): boolean {
    draftRevision.value++
    const trimmed = rawVal.trim()
    if (trimmed === '') {
      if (Object.prototype.hasOwnProperty.call(draft.value, key)) {
        const next = { ...draft.value }
        delete next[key]
        draft.value = next
      }
      delete invalidMappingInputs.value[key]
      delete fieldErrors.value[key]
      cleanupFieldError(key)
      return true
    }

    try {
      // Keep date-like scalars as text, as they arrive through the JSON API.
      const parsed = yaml.load(rawVal, { schema: yaml.JSON_SCHEMA })
      if (!isPlainObject(parsed)) {
        invalidMappingInputs.value[key] = rawVal
        const errMsg = uiText(
          `${key} 必须是有效 YAML 键值映射（非标量或列表）`,
          `${key} must be a valid YAML mapping (not scalar or list)`
        )
        fieldErrors.value[key] = errMsg
        error.value = errMsg
        return false
      }

      draft.value = { ...draft.value, [key]: cloneValue(parsed) }
      delete invalidMappingInputs.value[key]
      delete fieldErrors.value[key]
      cleanupFieldError(key)
      return true
    } catch (err: any) {
      invalidMappingInputs.value[key] = rawVal
      const reason = displayText(err?.message || '')
      const errMsg = uiText(
        `${key} YAML 格式无效${reason ? `: ${reason}` : ''}`,
        `${key} invalid YAML${reason ? `: ${reason}` : ''}`
      )
      fieldErrors.value[key] = errMsg
      error.value = errMsg
      return false
    }
  }

  function getString(key: string, fallback = ''): string {
    const val = draft.value[key]
    if (val === undefined || val === null) return fallback
    return String(val)
  }

  function setString(key: string, val: string) {
    draftRevision.value++
    const trimmed = typeof val === 'string' ? val.trim() : ''
    if (!trimmed) {
      if (Object.prototype.hasOwnProperty.call(draft.value, key)) {
        const next = { ...draft.value }
        delete next[key]
        draft.value = next
      }
    } else {
      draft.value = { ...draft.value, [key]: val }
    }
  }

  function getBool(key: string, fallback = false): boolean {
    const val = draft.value[key]
    if (typeof val === 'boolean') return val
    if (val === undefined || val === null) return fallback
    return Boolean(val)
  }

  function setBool(key: string, val: boolean) {
    draftRevision.value++
    draft.value = { ...draft.value, [key]: val }
  }

  function hasKey(key: string): boolean {
    return Object.prototype.hasOwnProperty.call(draft.value, key) && draft.value[key] !== undefined
  }

  function removeKey(key: string): void {
    let changed = false
    if (Object.prototype.hasOwnProperty.call(draft.value, key)) {
      const next = { ...draft.value }
      delete next[key]
      draft.value = next
      changed = true
    }
    if (invalidMappingInputs.value[key] !== undefined || fieldErrors.value[key] !== undefined) {
      delete invalidMappingInputs.value[key]
      delete fieldErrors.value[key]
      cleanupFieldError(key)
      changed = true
    }
    if (changed) {
      draftRevision.value++
    }
  }

  function onRawInput(val: string) {
    draftRevision.value++
    raw.value = val
  }

  function setPendingListInput(key: string, text: string) {
    if ((pendingListInputs.value[key] || '') === text) return
    draftRevision.value++
    if (text) pendingListInputs.value = { ...pendingListInputs.value, [key]: text }
    else {
      const next = { ...pendingListInputs.value }
      delete next[key]
      pendingListInputs.value = next
    }
  }

  function dismissPreview() {
    previewRequest++
    previewYaml.value = ''
    previewProbe.value = null
    previewDraftRevision.value = -1
  }

  async function load(force = false) {
    if (disposed || busy.value) return
    if (dirty.value && !force && !confirmDiscard()) return
    loading.value = true
    error.value = ''
    notice.value = ''
    const currentGen = ++generation.value
    const currentDraftRev = draftRevision.value
    try {
      const fetched = await api.get<DnsSettings>('/api/v1/settings/dns')
      if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) return
      apply(fetched)
    } catch (e: any) {
      if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) return
      error.value = displayText(e instanceof Error ? e.message : uiText('读取 DNS 设置失败', 'Failed to read DNS settings'))
    } finally {
      loading.value = false
    }
  }

  async function validate(input = raw.value, enabledOverride?: boolean): Promise<ValidatedDns> {
    validating.value = true
    try {
      return await api.post<ValidatedDns>('/api/v1/settings/dns/validate', {
        enabled: enabledOverride !== undefined ? enabledOverride : enabled.value,
        raw_yaml: input,
      })
    } finally {
      validating.value = false
    }
  }

  async function preview(): Promise<void> {
    if (disposed || !settings.value || busy.value) return
    if (hasPendingListInputs.value) {
      error.value = uiText('请先添加或清空待添加条目，再生成预览', 'Add or clear pending entries before previewing')
      return
    }
    if (mode.value === 'visual' && hasValidationErrors.value) {
      error.value = uiText('请先修正字段格式错误后再生成预览', 'Please correct field format errors before previewing')
      return
    }

    previewing.value = true
    error.value = ''
    const currentGen = ++generation.value
    const currentDraftRev = draftRevision.value
    const capturedEnabled = enabled.value
    const currentPreviewRequest = ++previewRequest

    try {
      const rawInput = mode.value === 'raw' ? raw.value : serializeDraftToYaml(draft.value, capturedEnabled)
      const validated = await api.post<ValidatedDns>('/api/v1/settings/dns/validate', {
        enabled: capturedEnabled,
        raw_yaml: rawInput,
      })
      // Guard against race conditions: draft or enabled changed while request in flight
      if (currentGen !== generation.value || currentDraftRev !== draftRevision.value || currentPreviewRequest !== previewRequest) {
        return
      }
      previewYaml.value = validated.raw_yaml
      previewProbe.value = cloneValue(validated.probe)
      previewDraftRevision.value = currentDraftRev
    } catch (e: any) {
      if (currentGen !== generation.value || currentDraftRev !== draftRevision.value || currentPreviewRequest !== previewRequest) {
        return
      }
      previewYaml.value = ''
      previewProbe.value = null
      previewDraftRevision.value = -1
      error.value = displayText(e instanceof Error ? e.message : uiText('生成 DNS 预览失败', 'Failed to generate DNS preview'))
    } finally {
      previewing.value = false
    }
  }

  async function switchMode(next: 'visual' | 'raw') {
    if (disposed || next === mode.value) return
    if (!settings.value || busy.value) return
    if (mode.value === 'visual' && hasValidationErrors.value) {
      error.value = uiText('请先修正字段格式错误后再切换模式', 'Please correct field format errors before switching modes')
      return
    }

    error.value = ''
    const currentGen = ++generation.value
    const currentDraftRev = draftRevision.value
    const capturedEnabled = enabled.value
    const wasDirty = contentDirty.value

    try {
      if (next === 'visual') {
        const parsed = await validate(raw.value, capturedEnabled)
        if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) {
          return
        }
        draft.value = cloneValue(parsed.config || {})
        raw.value = parsed.raw_yaml
        fieldErrors.value = {}
        invalidMappingInputs.value = {}
        draftRevision.value++
      } else {
        const yamlInput = serializeDraftToYaml(draft.value, capturedEnabled)
        const parsed = await validate(yamlInput, capturedEnabled)
        if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) {
          return
        }
        raw.value = parsed.raw_yaml
        draft.value = cloneValue(parsed.config || {})
        fieldErrors.value = {}
        invalidMappingInputs.value = {}
        draftRevision.value++
      }
      if (!wasDirty) rawBaseline.value = raw.value
      mode.value = next
    } catch (e: any) {
      if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) return
      error.value = displayText(e instanceof Error ? e.message : uiText('DNS 配置校验失败', 'DNS configuration validation failed'))
    }
  }

  async function compareServer() {
    if (disposed || !settings.value || busy.value) return
    // Accepted writes must finish their GET-only confirmation first.
    if (pendingSave.value) { await save(); return }
    comparing.value = true
    error.value = ''
    const currentGen = ++generation.value
    try {
      const fetched = await api.get<DnsSettings>('/api/v1/settings/dns')
      if (disposed || currentGen !== generation.value) return
      serverSnapshot.value = cloneValue(fetched)
      conflictChoices.value = {}
      saveConflict.value = true
      notice.value = uiText('已读取服务器副本，本地草稿未被替换。', 'Server copy read; local draft has not been replaced.')
    } catch (e) {
      if (disposed || currentGen !== generation.value) return
      error.value = uiText('读取服务器副本失败；保留草稿与上次比较，可重试。', 'Could not read server copy; draft and previous comparison preserved. Retry is safe.') + ' ' + displayText(e instanceof Error ? e.message : String(e))
    } finally {
      comparing.value = false
    }
  }

  async function rebaseDraft() {
    if (disposed || busy.value || !settings.value || !serverSnapshot.value || !canRebase.value) return
    rebasing.value = true
    error.value = ''
    notice.value = ''
    const currentGen = ++generation.value
    const currentDraftRev = draftRevision.value
    const base = effectiveConfig(settings.value.config, settings.value.enabled)
    const server = cloneValue(serverSnapshot.value)
    const choices = { ...conflictChoices.value }
    const capturedEnabled = enabled.value
    const current = () => !disposed && currentGen === generation.value && currentDraftRev === draftRevision.value
    try {
      // Validate the complete original input before normalization can erase any
      // invalid/unsupported raw content, then validate the selected merge.
      const local = await validate(mode.value === 'raw' ? raw.value : serializeDraftToYaml(draft.value, capturedEnabled), capturedEnabled)
      if (!current()) return
      const merged = mergeDns(base, effectiveConfig(local.config, capturedEnabled), effectiveConfig(server.config, server.enabled), choices)
      const mergedEnabled = merged.enable as boolean
      const normalized = await validate(serializeDraftToYaml(merged, mergedEnabled), mergedEnabled)
      if (!current()) return
      applying = true
      try {
        settings.value = server
        rawBaseline.value = server.raw_yaml
        draft.value = cloneValue(normalized.config)
        raw.value = normalized.raw_yaml
        enabled.value = mergedEnabled
        serverSnapshot.value = null
        saveConflict.value = false
        conflictChoices.value = {}
        fieldErrors.value = {}
        invalidMappingInputs.value = {}
        dismissPreview()
        draftRevision.value++
      } finally {
        applying = false
      }
      notice.value = uiText(`已基于服务器 revision ${server.revision} 生成并校验新草稿，尚未保存。检查变更后再保存；若服务器再次变化仍会保护草稿。`, `Merged draft validated against server revision ${server.revision}, not saved. Review changes and save; another server change will still protect your draft.`)
    } catch (e) {
      if (!current()) return
      error.value = uiText('未应用合并，原草稿已保留。', 'Merge not applied; original draft preserved.') + ' ' + displayText(e instanceof Error ? e.message : String(e))
    } finally {
      rebasing.value = false
    }
  }

  async function save() {
    if (disposed || !settings.value || busy.value || saveConflict.value) return
    if (!pendingSave.value && hasPendingListInputs.value) {
      error.value = uiText('请先添加或清空待添加条目，再保存', 'Add or clear pending entries before saving')
      return
    }
    if (!pendingSave.value && mode.value === 'visual' && hasValidationErrors.value) {
      error.value = uiText('请先修正字段格式错误后再保存', 'Please correct field format errors before saving')
      return
    }

    saving.value = true
    error.value = ''
    notice.value = ''
    const currentGen = ++generation.value
    const currentDraftRev = draftRevision.value
    const capturedEnabled = enabled.value
    const capturedRevision = settings.value.revision

    try {
      if (!pendingSave.value) {
        const rawInput = mode.value === 'raw' ? raw.value : serializeDraftToYaml(draft.value, capturedEnabled)
        const validated = await validate(rawInput, capturedEnabled)
        if (currentGen !== generation.value || currentDraftRev !== draftRevision.value) return

        const written = await api.put<DnsSettings>('/api/v1/settings/dns', {
          enabled: capturedEnabled,
          raw_yaml: validated.raw_yaml,
          expected_revision: capturedRevision,
        })
        if (currentGen !== generation.value) return

        // A successful PUT owns a real new revision, even if the confirmation GET fails.
        settings.value = cloneValue(written)
        pendingSave.value = { settings: cloneValue(written), draftRevision: currentDraftRev }
      }

      const pending = pendingSave.value!
      const confirmed = await api.get<DnsSettings>('/api/v1/settings/dns')
      if (currentGen !== generation.value) return

      if (
        confirmed.revision !== pending.settings.revision ||
        confirmed.enabled !== pending.settings.enabled ||
        confirmed.raw_yaml !== pending.settings.raw_yaml ||
        !deepEqual(confirmed.config, pending.settings.config)
      ) {
        pendingSave.value = null
        saveConflict.value = true
        serverSnapshot.value = cloneValue(confirmed)
        conflictChoices.value = {}
        error.value = uiText(
          `DNS 已写入 revision ${pending.settings.revision}，但服务器回读为 revision ${confirmed.revision}，内容或版本已变化。草稿已保留，请在下方比较并合并。`,
          `DNS was written at revision ${pending.settings.revision}, but the server returned revision ${confirmed.revision} with changed content or version. Draft preserved; compare and merge below.`
        )
        return
      }

      if (draftRevision.value === pending.draftRevision) {
        apply(confirmed)
        notice.value = uiText('DNS 设置已保存并从服务器重新读取。', 'DNS settings saved and reloaded from server.')
      } else {
        // Confirmation must not replace edits made after the accepted write.
        settings.value = cloneValue(confirmed)
        rawBaseline.value = confirmed.raw_yaml
        pendingSave.value = null
        notice.value = dirty.value
          ? uiText('上次保存已从服务器确认；之后的草稿修改仍未保存。', 'The previous save is confirmed; newer draft edits are still unsaved.')
          : uiText('DNS 设置已保存并从服务器重新读取。', 'DNS settings saved and reloaded from server.')
      }
    } catch (e: any) {
      if (currentGen !== generation.value) return
      if (pendingSave.value) {
        const reason = displayText(e instanceof Error ? e.message : uiText('读取失败', 'Read failed'))
        error.value = uiText(
          `服务器已接受 DNS 保存（revision ${pendingSave.value.settings.revision}），但回读失败。草稿已保留；点击“确认保存结果”只会重新读取，不会重复提交。${reason}`,
          `The server accepted the DNS save (revision ${pendingSave.value.settings.revision}), but read-back failed. Draft preserved; Confirm save only retries the read, not the write. ${reason}`
        )
      } else if (e?.status === 409) {
        saveConflict.value = true
        serverSnapshot.value = null
        conflictChoices.value = {}
        error.value = uiText(
          'DNS 设置已被其他操作更新（revision 冲突）；草稿已保留，原 revision 未变，不会自动覆盖新版本。请读取服务器副本，比较并合并。',
          'DNS settings updated by another operation (revision conflict); draft and original revision preserved. The newer version will not be overwritten automatically. Read the server copy to compare and merge.'
        )
      } else {
        error.value = displayText(e instanceof Error ? e.message : uiText('保存 DNS 设置失败；草稿已保留', 'Failed to save DNS settings; draft preserved'))
      }
    } finally {
      saving.value = false
    }
  }

  return {
    settings,
    enabled,
    raw,
    draft,
    mode,
    loading,
    saving,
    saveNeedsConfirmation,
    saveConflict,
    serverSnapshot,
    conflictChoices,
    comparing,
    rebasing,
    localDocument,
    draftChanges,
    conflictChanges,
    unresolvedConflicts,
    canRebase,
    compareServer,
    chooseConflict,
    rebaseDraft,
    validating,
    previewing,
    busy,
    previewYaml,
    previewProbe,
    previewDraftRevision,
    isPreviewStale,
    error,
    notice,
    fieldErrors,
    invalidMappingInputs,
    pendingListInputs,
    hasPendingListInputs,
    hasValidationErrors,
    visualDirty,
    dirty,
    draftRevision,
    generation,

    apply,
    getList,
    setList,
    addListItem,
    removeListItem,
    moveListItem,
    pasteListItems,
    getListText,
    setListText,
    getYamlMappingText,
    setYamlMappingText,
    getString,
    setString,
    getBool,
    setBool,
    hasKey,
    removeKey,
    setPendingListInput,
    onRawInput,
    dismissPreview,

    load,
    validate,
    preview,
    switchMode,
    save,
    confirmDiscard,
  }
}
