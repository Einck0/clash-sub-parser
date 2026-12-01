<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import {
  ArrowPathIcon,
  EyeIcon,
  InformationCircleIcon,
  XMarkIcon,
} from '@heroicons/vue/24/outline'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import SettingsSections from '../settings/SettingsSections.vue'
import { useDnsDraft } from './useDnsDraft'
import {
  DNS_COMMON_FIELDS,
  DNS_RESOLVER_FIELDS,
  DNS_BEHAVIOR_FIELDS,
  DNS_ADVANCED_GROUPS,
  getUnknownKeys,
  matchesDnsField,
} from './dnsFields'
import DnsFieldControl from './DnsFieldControl.vue'
import DnsGroupCard from './DnsGroupCard.vue'
import DnsConflictPanel from './DnsConflictPanel.vue'
import DnsProbeStatus from './DnsProbeStatus.vue'
import { displayDnsValue } from './dnsWorkspace'

const {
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
  draftRevision,
  previewDraftRevision,
  compareServer,
  chooseConflict,
  rebaseDraft,
  previewing,
  busy,
  previewYaml,
  previewProbe,
  isPreviewStale,
  error,
  notice,
  fieldErrors,
  invalidMappingInputs,
  pendingListInputs,
  hasPendingListInputs,
  hasValidationErrors,
  dirty,
  addListItem,
  removeListItem,
  moveListItem,
  pasteListItems,
  setListText,
  setPendingListInput,
  setYamlMappingText,
  setString,
  setBool,
  removeKey,
  onRawInput,
  dismissPreview,
  load,
  preview,
  switchMode,
  save,
} = useDnsDraft()

const viewElement = ref<HTMLElement | null>(null)
const fieldSearch = ref('')
const commonSections = [
  { id: 'resolvers', titleZh: '解析器用途', titleEn: 'Resolver roles', fields: DNS_RESOLVER_FIELDS },
  { id: 'behavior', titleZh: '客户端解析行为', titleEn: 'Client resolution behavior', fields: DNS_BEHAVIOR_FIELDS },
]
const matchingFieldCount = computed(() => [
  ...DNS_COMMON_FIELDS,
  ...DNS_ADVANCED_GROUPS.flatMap((group) => group.fields),
].filter((field) => matchesDnsField(field, fieldSearch.value)).length)
const commonMatches = computed(() => DNS_COMMON_FIELDS.some((field) => matchesDnsField(field, fieldSearch.value) || Boolean(fieldErrors.value[field.key])))
const advancedMatches = computed(() => DNS_ADVANCED_GROUPS.some((group) => group.fields.some((field) => matchesDnsField(field, fieldSearch.value) || Boolean(fieldErrors.value[field.key]))))

const unknownKeys = computed(() => {
  return getUnknownKeys(draft.value)
})

const dnsDisabledNotice = computed(() => {
  if (!settings.value || saveNeedsConfirmation.value || saveConflict.value) return null
  if (!enabled.value && !settings.value.enabled) {
    return {
      type: 'saved-disabled',
      text: uiText(
        '客户端 DNS 当前已停用。配置草稿已保留，导出的客户端订阅配置中将包含 enable: false。',
        'Client DNS is currently disabled. Draft settings are preserved, and exported client configuration contains enable: false.'
      ),
    }
  }
  if (!enabled.value && settings.value.enabled) {
    return {
      type: 'draft-disabled',
      text: uiText(
        '草稿中已关闭客户端 DNS（未保存）。需点击保存后，导出的客户端订阅配置才会变为 enable: false；当前草稿已保留。',
        'Client DNS is disabled in draft (unsaved). Exported client configuration will change to enable: false only after saving; draft is preserved.'
      ),
    }
  }
  if (enabled.value && !settings.value.enabled) {
    return {
      type: 'draft-enabled',
      text: uiText(
        '草稿中已开启客户端 DNS（未保存）。需点击保存后，导出的客户端订阅配置才会启用 DNS。',
        'Client DNS is enabled in draft (unsaved). Exported client configuration will enable DNS only after saving.'
      ),
    }
  }
  return null
})

async function clearPreview() {
  dismissPreview()
  await nextTick()
  const trigger = viewElement.value?.querySelector<HTMLButtonElement>('[data-testid="dns-preview-btn"]')
  // The trigger can stay disabled for pending input, invalid fields or an
  // in-flight request. Closing removes its own button, so keep focus within
  // the stable DNS region without relaxing any action guard.
  if (trigger && !trigger.disabled) trigger.focus({ preventScroll: true })
  else viewElement.value?.focus({ preventScroll: true })
}

async function reviewPendingEntries() {
  if (mode.value !== 'visual') await switchMode('visual')
  if (mode.value !== 'visual') return
  fieldSearch.value = ''
  await nextTick()
  const firstKey = Object.keys(pendingListInputs.value).find((key) => pendingListInputs.value[key].trim())
  const inputs = viewElement.value?.querySelectorAll<HTMLInputElement>('[data-pending-field]')
  Array.from(inputs || []).find((input) => input.dataset.pendingField === firstKey)?.focus()
}

async function runWithFocus(action: () => Promise<void>, target: string) {
  await action()
  await nextTick()
  viewElement.value?.querySelector<HTMLElement>(error.value ? '[data-testid="dns-error"]' : target)?.focus()
}

async function onModeKey(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const next = event.key === 'Home' ? 'visual' : event.key === 'End' ? 'raw' : mode.value === 'visual' ? 'raw' : 'visual'
  await switchMode(next)
  await nextTick()
  viewElement.value?.querySelector<HTMLButtonElement>(`[data-testid="dns-${mode.value}-tab"]`)?.focus()
}

onMounted(() => {
  void load(true)
})
</script>

<template>
  <section
    ref="viewElement"
    tabindex="-1"
    class="space-y-4 pb-8 min-w-0"
    data-testid="dns-view"
    :aria-label="uiText('DNS 配置与探针证据', 'DNS settings and probe evidence')"
  >
    <!-- Top Shared Navigation: CSP / DNS / Chains -->
    <SettingsSections active="dns" />

    <header class="space-y-1">
      <h1 class="text-xl sm:text-2xl font-semibold tracking-tight">{{ uiText('DNS 配置与探针工作区', 'DNS configuration and probe workspace') }}</h1>
      <p class="text-sm text-base-content/65">{{ uiText('管理客户端导出配置，以及 CSP 探针的节点地址 / 动态 ECH 解析来源。草稿、保存版本与实际运行证据分别显示；不会改变 CSP 宿主机的 DNS。', 'Manage client-export DNS settings and resolution sources for CSP probe node addresses / dynamic ECH. Drafts, saved settings and actual runtime evidence are shown separately. This does not change the CSP host’s DNS.') }}</p>
    </header>

    <dl v-if="settings" class="grid grid-cols-1 sm:grid-cols-3 border border-base-300 rounded-xl bg-base-100 divide-y sm:divide-y-0 sm:divide-x divide-base-300" data-testid="dns-workspace-status">
      <div class="p-4 min-w-0">
        <dt class="text-xs text-base-content/65">{{ uiText('1 · 服务器基线', '1 · Server baseline') }}</dt>
        <dd class="text-base font-semibold mt-1">rev {{ settings.revision }} · {{ settings.enabled ? uiText('DNS 开启', 'DNS enabled') : uiText('DNS 关闭', 'DNS disabled') }}</dd>
        <dd class="text-xs text-base-content/60 mt-1 break-words">{{ saveNeedsConfirmation ? uiText('写入已接受 · 等待读回确认', 'Write accepted · awaiting read-back') : settings.source === 'default' ? uiText('内置默认值 · 尚未保存', 'Built-in defaults · not yet saved') : settings.updated_at || uiText('已读取服务器配置', 'Server configuration read') }}</dd>
      </div>
      <div class="p-4 min-w-0">
        <dt class="text-xs text-base-content/65">{{ uiText('2 · 本地草稿', '2 · Local draft') }}</dt>
        <dd class="text-base font-semibold mt-1">{{ uiText('草稿', 'Draft') }} #{{ draftRevision }} · {{ enabled ? 'enable: true' : 'enable: false' }}</dd>
        <dd class="text-xs text-base-content/60 mt-1">{{ localDocument.error ? uiText('原始 YAML 尚不能比较', 'Raw YAML cannot be compared yet') : uiText(`${draftChanges.length} 个字段变更`, `${draftChanges.length} changed keys`) }}{{ hasPendingListInputs ? uiText(' · 还有待添加输入', ' · pending input remains') : '' }}</dd>
      </div>
      <div class="p-4 min-w-0">
        <dt class="text-xs text-base-content/65">{{ uiText('3 · 客户端导出', '3 · Client export') }}</dt>
        <dd class="text-base font-semibold mt-1">{{ saveNeedsConfirmation || saveConflict ? uiText('需确认服务器版本', 'Confirm server revision') : uiText('使用已保存版本', 'Uses saved revision') }}</dd>
        <dd class="text-xs text-base-content/60 mt-1">{{ uiText('预览不写入。保存确认后，重新获取客户端订阅以应用；不证明客户端联网。', 'Preview does not write. After save confirmation, fetch the subscription again to apply it; client connectivity is not verified.') }}</dd>
      </div>
    </dl>

    <DnsProbeStatus v-if="settings" :probe="settings.probe" context="saved" :revision="settings.revision" />

    <details v-if="settings" class="rounded-xl border border-base-300 bg-base-100 p-3 text-xs min-w-0" data-testid="dns-probe-guide">
      <summary class="cursor-pointer font-medium">{{ uiText('探针 DNS 职责、补缺与能力边界', 'Probe DNS roles, missing-configuration defaults and capability limits') }}</summary>
      <ul class="mt-3 space-y-2 list-disc pl-4 text-base-content/75 break-words [overflow-wrap:anywhere]">
        <li>{{ uiText('节点地址和动态 ECH 优先使用 proxy-server-nameserver，缺少时复用 nameserver；上游域名引导使用 default-nameserver。仍缺少时使用 auto，内置公共 DNS 后备为 223.5.5.5 / 1.1.1.1；部署禁用公共后备时需系统 DNS 快照。显式配置失败不会偷偷切到 auto。', 'Node addresses and dynamic ECH prefer proxy-server-nameserver, falling back to nameserver when absent. Upstream hostname bootstrap uses default-nameserver. Missing roles use auto with built-in public DNS fallback 223.5.5.5 / 1.1.1.1; deployments disabling public fallback require a system DNS snapshot. Explicit configuration failures never silently switch to auto.') }}</li>
        <li>{{ uiText('从未保存的默认配置不视为管理配置；关闭上方开关后，客户端导出 enable:false，但探针选择 auto，并非关闭全部 DNS。修改草稿不会立即改变已保存配置或在途运行。', 'Never-saved defaults are not managed configuration. Turning off the toggle exports enable:false for clients, while the probe selects auto; this does not disable all DNS. Draft edits do not immediately change saved settings or in-flight runs.') }}</li>
        <li>{{ uiText('普通代理目标仍由远端解析；WireGuard 等 L3 协议使用自身目标解析路径。main 的 fallback/filter 用于地址解析，不保证恢复 HTTPS65/ECH；direct-nameserver 仅影响核心真实 DIRECT 消费者。', 'Ordinary proxy targets remain remotely resolved; L3 protocols such as WireGuard use their own target-resolution path. Main fallback/filter handles addresses and does not guarantee HTTPS65/ECH recovery. direct-nameserver affects only genuine core DIRECT consumers.') }}</li>
        <li>{{ uiText('探针支持有界普通 DoH；暂不支持 H3/DoQ、prefer-h3:true、依赖 GeoIP/规则资源的筛选与接口/代理/规则出站后缀；显式 #DIRECT 除外。不支持不会静默降级，也不阻止合法客户端配置保存或导出。', 'The probe supports bounded ordinary DoH, but not H3/DoQ, prefer-h3:true, GeoIP/rule-resource-dependent filters or interface/proxy/rule egress suffixes; explicit #DIRECT is supported. Unsupported configuration is not silently downgraded and does not block valid client saves or exports.') }}</li>
      </ul>
    </details>

    <!-- DNS-local responsive toolbar: Accessible SR-only title, natural wrapping on mobile -->
    <div
      class="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5 sm:gap-3 min-w-0 w-full"
      data-testid="page-toolbar"
    >
      <!-- Left controls: Enable toggle and mode tabs -->
      <div class="flex flex-wrap items-center gap-2 min-w-0" data-testid="toolbar-controls">
        <label
          class="flex items-center gap-2 px-3 py-1.5 rounded-lg bg-base-200/80 border border-base-300 cursor-pointer select-none transition-opacity shrink-0"
          :class="{ 'opacity-50 pointer-events-none': busy || !settings }"
          data-testid="dns-enabled-label"
        >
          <input
            v-model="enabled"
            data-testid="dns-enabled"
            type="checkbox"
            class="toggle toggle-primary toggle-sm shrink-0"
            :disabled="busy || !settings"
          />
          <span class="text-xs font-semibold whitespace-nowrap">{{ uiText('启用客户端 DNS', 'Enable Client DNS') }}</span>
        </label>

        <div class="join shrink-0" role="tablist" :aria-label="uiText('DNS 编辑模式', 'DNS Edit Mode')" @keydown="onModeKey">
          <button
            role="tab"
            :aria-selected="mode === 'visual'"
            :tabindex="mode === 'visual' ? 0 : -1"
            id="dns-visual-tab"
            aria-controls="dns-visual-panel"
            class="btn btn-sm join-item"
            :class="mode === 'visual' ? 'btn-primary' : 'btn-ghost'"
            data-testid="dns-visual-tab"
            :disabled="busy || !settings"
            @click="switchMode('visual')"
          >
            {{ uiText('可视配置', 'Visual Editor') }}
          </button>
          <button
            role="tab"
            :aria-selected="mode === 'raw'"
            :tabindex="mode === 'raw' ? 0 : -1"
            id="dns-raw-tab"
            aria-controls="dns-raw-panel"
            class="btn btn-sm join-item"
            :class="mode === 'raw' ? 'btn-primary' : 'btn-ghost'"
            data-testid="dns-raw-tab"
            :disabled="busy || !settings"
            @click="switchMode('raw')"
          >
            Raw YAML
          </button>
        </div>
      </div>

      <!-- Right actions: Status badges and reload button -->
      <div
        v-if="settings"
        class="flex flex-wrap items-center justify-between sm:justify-end gap-2 w-full sm:w-auto pt-0.5 sm:pt-0"
        data-testid="toolbar-actions"
      >
        <div class="flex items-center gap-1.5">
          <!-- Dirty indicator badge -->
          <span
            v-if="dirty"
            class="badge badge-sm badge-warning font-semibold text-[11px]"
            data-testid="dns-dirty-badge"
          >
            {{ saveNeedsConfirmation ? uiText('保存待确认', 'Save unconfirmed') : saveConflict ? uiText('版本冲突', 'Revision conflict') : uiText('未保存', 'Unsaved') }}
          </span>
          <span
            v-else
            class="badge badge-sm badge-ghost opacity-60 text-[11px]"
            data-testid="dns-clean-badge"
          >
            {{ settings.source === 'default' ? uiText('默认配置', 'Default config') : uiText('已保存', 'Saved') }}
          </span>

          <span class="badge badge-sm badge-neutral font-mono text-[11px] opacity-75">
            rev {{ settings.revision }}
          </span>
        </div>

        <button
          class="btn btn-ghost btn-sm text-xs shrink-0"
          :disabled="busy"
          data-testid="dns-reload"
          @click="load(false)"
        >
          <ArrowPathIcon class="w-3.5 h-3.5 mr-1" />
          {{ uiText('重新载入', 'Reload') }}
        </button>
      </div>
    </div>

    <!-- DNS Status Alert (shows when either saved is off, or draft differs from saved) -->
    <div
      v-if="dnsDisabledNotice"
      role="status"
      data-testid="dns-disabled-notice"
      class="alert bg-base-200/90 border border-base-300 text-base-content/80 shadow-xs py-2 px-3 text-xs flex items-start gap-2 rounded-xl"
    >
      <InformationCircleIcon class="w-4 h-4 text-warning shrink-0 mt-0.5" aria-hidden="true" />
      <span class="min-w-0 flex-1 break-words [overflow-wrap:anywhere]">{{ dnsDisabledNotice.text }} {{ uiText('保存为停用或尚未保存时，探针使用 auto，而非关闭 DNS；在途运行仍保持原配置。', 'When saved as disabled or never saved, the probe uses auto rather than turning DNS off; in-flight runs retain their configuration.') }}</span>
    </div>

    <!-- Loading / Status Alerts -->
    <div v-if="loading" role="status" class="alert shadow-xs py-2 px-3">
      <span class="loading loading-spinner loading-xs text-primary" />
      <span class="text-xs font-medium">{{ uiText('正在读取 DNS 设置…', 'Loading DNS settings…') }}</span>
    </div>

    <div v-if="error" role="alert" tabindex="-1" data-testid="dns-error" class="alert alert-error shadow-xs py-2 px-3 flex flex-col sm:flex-row items-start">
      <span class="text-xs font-medium flex-1 min-w-0 break-words [overflow-wrap:anywhere]">{{ displayText(error) }}</span>
      <button
        class="btn btn-sm btn-ghost border-current/30 text-xs shrink-0"
        :disabled="busy"
        data-testid="dns-error-retry"
        @click="saveNeedsConfirmation ? runWithFocus(save, '[data-testid=dns-changes]') : saveConflict ? runWithFocus(compareServer, '#dns-conflict-heading') : load(false)"
      >
        {{ saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save result') : saveConflict ? uiText('读取服务器副本', 'Read server copy') : uiText('重试 / 重载', 'Retry / Reload') }}
      </button>
    </div>

    <div v-if="notice" role="status" class="alert alert-success shadow-xs py-2 px-3">
      <span class="text-xs font-medium min-w-0 break-words">{{ notice }}</span>
    </div>

    <div v-if="saveNeedsConfirmation || saveConflict" role="status" data-testid="dns-save-state" class="rounded-xl border border-warning/40 bg-warning/10 p-3 text-xs break-words">
      {{ saveNeedsConfirmation
        ? uiText('DNS 已写入，但回读确认尚未完成。确认保存结果只会读取服务器，不会重复写入；仍可保留或复制当前草稿。', 'DNS was written, but read-back confirmation is pending. Confirm save only reads the server; it does not write again. You can keep or copy the draft.')
        : uiText('检测到服务器版本冲突。当前草稿与原 revision 已保留，保存已暂停；读取服务器副本后，可逐项比较并合并为新草稿。', 'A server revision conflict was detected. Draft and original revision are preserved; saving is paused. Read the server copy, compare keys, and merge into a new draft.') }}
    </div>

    <div v-if="hasPendingListInputs" role="status" data-testid="dns-pending-entries" class="rounded-xl border border-warning/40 bg-warning/10 p-3 text-xs break-words space-y-2">
      <p>{{ uiText('还有尚未添加的条目。请返回可视配置，点击对应字段的“添加”或清空输入后，再预览或保存。重载与离开页面会询问是否放弃。', 'Some entries have not been added. In the visual editor, add them to their fields or clear the inputs before previewing or saving. Reloading or leaving asks before discarding them.') }}</p>
      <ul class="space-y-1 font-mono">
        <li v-for="(text, key) in pendingListInputs" :key="key" class="break-all flex flex-wrap items-start gap-2"><span class="flex-1 min-w-0">{{ key }}: {{ text }}</span><button type="button" class="btn btn-xs btn-ghost shrink-0" :disabled="busy" :aria-label="uiText('清空 ' + key + ' 待添加输入', 'Clear pending input for ' + key)" :data-testid="`dns-clear-pending-${key}`" @click="setPendingListInput(String(key), '')">{{ uiText('清空输入', 'Clear input') }}</button></li>
      </ul>
      <button type="button" class="btn btn-xs btn-ghost" :disabled="busy" data-testid="dns-review-pending" @click="reviewPendingEntries">{{ uiText('检查待添加条目', 'Review pending entries') }}</button>
    </div>

    <DnsConflictPanel
      v-if="saveConflict && settings"
      :base-revision="settings.revision"
      :server-revision="serverSnapshot?.revision"
      :changes="conflictChanges"
      :choices="conflictChoices"
      :unresolved="unresolvedConflicts"
      :local-error="localDocument.error"
      :blocked-inputs="hasPendingListInputs || hasValidationErrors"
      :busy="busy"
      :comparing="comparing"
      :rebasing="rebasing"
      :can-rebase="canRebase"
      @compare="runWithFocus(compareServer, '#dns-conflict-heading')"
      @choose="chooseConflict"
      @rebase="runWithFocus(rebaseDraft, '[data-testid=dns-changes]')"
    />

    <!-- Main Configuration Card -->
    <template v-if="settings">
      <section class="card min-w-0 bg-base-200/80 border border-base-300 rounded-2xl shadow-xs">
        <div class="card-body p-4 sm:p-6 space-y-6">
          <div v-if="mode === 'visual'" class="space-y-2">
            <div class="flex items-center gap-2">
              <input
                v-model="fieldSearch"
                type="search"
                class="input input-sm w-full min-w-0"
                data-testid="dns-field-search"
                :aria-label="uiText('查找 DNS 字段', 'Find DNS fields')"
                :placeholder="uiText('查找字段名称、配置键或说明…', 'Find a field by name, key, or description…')"
              />
              <button v-if="fieldSearch" type="button" class="btn btn-sm btn-ghost shrink-0" @click="fieldSearch = ''">
                {{ uiText('清除', 'Clear') }}
              </button>
            </div>
            <p v-if="fieldSearch.trim()" role="status" class="text-xs text-base-content/65" data-testid="dns-field-search-result">
              {{ matchingFieldCount ? uiText('找到 ' + matchingFieldCount + ' 个字段；高级分区已展开，筛选不会修改草稿。', matchingFieldCount + ' fields found. Advanced sections are expanded; filtering does not change the draft.') : uiText('没有匹配的可视字段。可清除搜索，或在 Raw YAML 中查看全部自定义键。', 'No matching visual fields. Clear the search, or use Raw YAML to view all custom keys.') }}
            </p>
          </div>

          <!-- Keep visual controls mounted so unsubmitted quick-entry text survives mode switches. -->
          <div v-show="mode === 'visual'" id="dns-visual-panel" role="tabpanel" aria-labelledby="dns-visual-tab" class="space-y-6">
            <!-- Section 1: 常用核心配置 (Core Settings - Upfront & Not Folded) -->
            <div v-show="commonMatches" class="space-y-3" data-testid="dns-common-section">
              <div class="flex items-center justify-between pb-1.5 border-b border-base-300/60">
                <div>
                  <h3 class="text-base font-semibold text-base-content/90">
                    {{ uiText('解析职责与行为', 'Resolver roles and behavior') }}
                  </h3>
                  <p class="text-[11px] text-base-content/60 mt-0.5" data-testid="dns-resolver-guide">
                    {{ uiText('先区分普通查询、上游域名引导、代理节点域名、直连与后备解析。更改仅作用于草稿，不会自动填入或替换服务器。', 'Separate ordinary queries, upstream bootstrap, proxy-node hostnames, direct traffic, and fallback. Changes stay in your draft; no server is inserted or replaced automatically.') }}
                  </p>
                </div>
              </div>

              <div
                v-for="section in commonSections"
                v-show="section.fields.some((field) => matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key]))"
                :key="section.id"
                class="space-y-2"
                :data-testid="`dns-${section.id}-section`"
              >
                <h4 class="text-sm font-semibold text-base-content/85">{{ uiText(section.titleZh, section.titleEn) }}</h4>
                <div class="grid grid-cols-1 xl:grid-cols-2 gap-3 sm:gap-4">
                  <DnsFieldControl
                    v-for="field in section.fields"
                    v-show="matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key])"
                    :key="field.key"
                    :class="{ 'xl:col-span-2': field.key === 'fake-ip-filter' }"
                    :field="field"
                    :draft="draft"
                    :field-error="fieldErrors[field.key]"
                    :invalid-mapping-input="invalidMappingInputs[field.key]"
                    :pending-list-input="pendingListInputs[field.key]"
                    :disabled="busy"
                    @pending-list-input="setPendingListInput"
                    @update-list="setListText"
                    @add-list-item="addListItem"
                    @remove-list-item="removeListItem"
                    @move-list-item="moveListItem"
                    @paste-list-items="pasteListItems"
                    @update-scalar="setString"
                    @update-bool="setBool"
                    @update-yaml="setYamlMappingText"
                    @remove-key="removeKey"
                  />
                </div>
              </div>
            </div>

            <!-- Advanced policies, cache and routing switches -->
            <div v-show="advancedMatches" class="space-y-3 pt-2" data-testid="dns-advanced-section">
              <div class="flex items-center justify-between pb-1.5 border-b border-base-300/60">
                <div>
                  <h3 class="text-xs sm:text-sm font-bold uppercase tracking-wider text-base-content/90">
                    {{ uiText('高级与扩展配置', 'Advanced & Policy Settings') }}
                  </h3>
                  <p class="text-[11px] text-base-content/60 mt-0.5">
                    {{ uiText('按需配置自然 YAML 解析策略映射、缓存与客户端路由开关；未配置项遵循客户端缺省。', 'Configure natural YAML routing policies, caching, and routing flags as needed; unconfigured options use core defaults.') }}
                  </p>
                </div>
              </div>

              <div class="space-y-3">
                <DnsGroupCard
                  v-for="group in DNS_ADVANCED_GROUPS"
                  v-show="group.fields.some((field) => matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key]))"
                  :key="group.id"
                  :group="group"
                  :search="fieldSearch"
                  :draft="draft"
                  :field-errors="fieldErrors"
                  :invalid-mapping-inputs="invalidMappingInputs"
                  :pending-list-inputs="pendingListInputs"
                  :disabled="busy"
                  @pending-list-input="setPendingListInput"
                  @update-list="setListText"
                  @add-list-item="addListItem"
                  @remove-list-item="removeListItem"
                  @move-list-item="moveListItem"
                  @paste-list-items="pasteListItems"
                  @update-scalar="setString"
                  @update-bool="setBool"
                  @update-yaml="setYamlMappingText"
                  @remove-key="removeKey"
                />
              </div>
            </div>

            <!-- Section 3: 保全自定义/扩展字段 (Preserved Custom Keys) -->
            <div
              v-if="unknownKeys.length > 0"
              class="p-3 sm:p-4 rounded-xl bg-base-300/30 border border-base-300/70 text-xs space-y-2"
              data-testid="dns-unknown-keys"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span class="font-medium text-base-content/80">
                    {{ uiText('已保全自定义/扩展字段 (' + unknownKeys.length + ')：', 'Preserved custom/extended fields (' + unknownKeys.length + '):') }}
                  </span>
                  <span
                    v-for="key in unknownKeys"
                    :key="key"
                    class="badge badge-sm badge-outline font-mono text-[10px] h-auto whitespace-normal break-all"
                  >
                    {{ key }}
                  </span>
                </div>
                <button
                  class="btn btn-ghost btn-xs text-primary"
                  :disabled="busy"
                  @click="switchMode('raw')"
                >
                  {{ uiText('切换至 Raw YAML 模式编辑', 'Switch to Raw YAML to edit') }}
                </button>
              </div>
              <p class="text-[10px] text-base-content/50">
                {{ uiText('未知字段在可视模式中完整保留，保存时与当前草稿合并提交。', 'Custom keys are preserved in visual mode and merged atomically upon save.') }}
              </p>
            </div>
          </div>

          <!-- Mode 2: Raw YAML Mode -->
          <div v-if="mode === 'raw'" id="dns-raw-panel" role="tabpanel" aria-labelledby="dns-raw-tab" class="space-y-2">
            <div class="flex items-center justify-between">
              <div>
                <span class="text-xs sm:text-sm font-semibold text-base-content/90">
                  {{ uiText('完整 YAML 配置草稿', 'Full YAML Configuration Draft') }}
                </span>
                <p class="text-[11px] text-base-content/60 mt-0.5">
                  {{ uiText('完整标准与自定义字段；保存时由服务端规范化。顶部启用开关是 enable 的最终值。无效 YAML 留在本地，不能被预览或保存绕过。', 'All standard and custom fields; normalized by the server on save. The top enable toggle is authoritative for enable. Invalid YAML remains local and cannot be bypassed by preview or save.') }}
                </p>
              </div>
            </div>

            <textarea
              :value="raw"
              data-testid="dns-raw-editor"
              :aria-label="uiText('完整 YAML 配置草稿', 'Full YAML Configuration Draft')"
              class="textarea min-h-96 font-mono text-xs w-full bg-base-100 border border-base-300 rounded-xl leading-relaxed"
              spellcheck="false"
              :disabled="busy"
              @input="e => onRawInput((e.target as HTMLTextAreaElement).value)"
              @change="e => onRawInput((e.target as HTMLTextAreaElement).value)"
            />
          </div>

          <section tabindex="-1" class="space-y-3 border-t border-base-300 pt-5 min-w-0" data-testid="dns-changes" aria-labelledby="dns-changes-heading">
            <h2 id="dns-changes-heading" class="text-base font-semibold">{{ uiText('检查草稿变更', 'Review draft changes') }} <span class="text-xs font-normal text-base-content/60">rev {{ settings.revision }} → #{{ draftRevision }}</span></h2>
            <p v-if="localDocument.error" class="text-sm text-warning break-words [overflow-wrap:anywhere]">{{ uiText('尚不能比较原始草稿：', 'Cannot compare raw draft yet: ') }}{{ localDocument.error }}</p>
            <p v-else-if="!draftChanges.length" class="text-sm text-base-content/65">{{ dirty ? uiText('配置值尚无差异，但有待处理的本地输入或保存状态。', 'No configuration-value changes, but local input or save state still needs attention.') : uiText('草稿与服务器基线一致。', 'Draft matches the server baseline.') }}</p>
            <details v-for="change in draftChanges" :key="change.key" class="border border-base-300 rounded-lg p-3 min-w-0" :data-testid="`dns-change-${change.key}`">
              <summary class="cursor-pointer text-sm break-all"><code>{{ change.key }}</code> · {{ !change.local.present ? uiText('删除键', 'Remove key') : !change.base.present ? uiText('新增', 'Add') : uiText('修改', 'Change') }}</summary>
              <dl class="grid grid-cols-1 lg:grid-cols-2 gap-3 mt-3 min-w-0">
                <div class="min-w-0"><dt class="text-xs text-base-content/65 mb-1">{{ uiText('服务器基线', 'Server baseline') }}</dt><dd><pre class="font-mono text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere] bg-base-100 p-2 rounded max-h-52 overflow-y-auto" tabindex="0">{{ displayDnsValue(change.base) }}</pre></dd></div>
                <div class="min-w-0"><dt class="text-xs text-base-content/65 mb-1">{{ uiText('当前草稿', 'Current draft') }}</dt><dd><pre class="font-mono text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere] bg-base-100 p-2 rounded max-h-52 overflow-y-auto" tabindex="0">{{ displayDnsValue(change.local) }}</pre></dd></div>
              </dl>
            </details>
            <p v-if="hasPendingListInputs || hasValidationErrors" class="text-xs text-warning">{{ uiText('待添加文本和格式无效的字段也是本地草稿；未计入上方配置值，必须先处理才能预览、合并或保存。', 'Pending text and invalid fields are local draft data too. They are not included in the configuration values above; resolve them before preview, merge, or save.') }}</p>
          </section>

          <!-- Read-only YAML Preview Panel (Generated by validate endpoint) -->
          <div
            v-if="previewYaml"
            class="p-3 sm:p-4 rounded-xl bg-base-100/90 border border-primary/30 shadow-xs space-y-2"
            data-testid="dns-preview-section"
          >
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0 flex flex-wrap items-center gap-2">
                <EyeIcon class="w-4 h-4 text-primary shrink-0" />
                <span class="text-xs font-bold text-base-content">
                  {{ uiText('当前草稿规范化 DNS 配置块预览', 'Current Draft Normalized DNS Block Preview') }} · #{{ previewDraftRevision }}
                </span>
                <!-- Current vs Stale preview status badge -->
                <span
                  v-if="!isPreviewStale"
                  class="badge badge-sm badge-success text-[10px] h-auto whitespace-normal"
                  data-testid="dns-preview-status-current"
                >
                  {{ uiText('当前草稿预览 (最新)', 'Current draft preview (latest)') }}
                </span>
                <span
                  v-else
                  class="badge badge-sm badge-warning text-[10px] h-auto whitespace-normal"
                  data-testid="dns-preview-status-stale"
                >
                  {{ uiText('草稿已变更 (预览已过时)', 'Draft changed (preview stale)') }}
                </span>
                <span class="badge badge-sm badge-neutral text-[10px]">
                  {{ uiText('只读 (未持久化)', 'Read-only (not saved)') }}
                </span>
              </div>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-circle shrink-0"
                data-testid="dns-close-preview"
                :aria-label="uiText('关闭预览', 'Close preview')"
                :title="uiText('关闭预览', 'Close preview')"
                @click="clearPreview"
              >
                <XMarkIcon class="w-4 h-4" aria-hidden="true" />
              </button>
            </div>

            <p class="text-[11px] text-base-content/60">
              {{ uiText('此预览只校验当前草稿的配置结构并由服务器规范化，尚未保存。保存并确认后，重新获取订阅才会使用该 DNS 配置。它不是实际订阅导出，也不能验证客户端网络、DNS 可达性或代理启动。', 'This preview validates configuration structure and normalizes the draft on the server; it is not saved. After save confirmation, fetch the subscription again to use it. This is not an actual subscription export and does not verify client connectivity, DNS reachability, or proxy bootstrap.') }}
            </p>

            <DnsProbeStatus :probe="previewProbe" context="preview" :stale="isPreviewStale" />

            <textarea
              readonly
              :value="previewYaml"
              data-testid="dns-preview-yaml"
              :aria-label="uiText('当前草稿规范化 DNS 配置块', 'Current draft normalized DNS block')"
              class="textarea min-h-48 font-mono text-xs w-full bg-base-200/50 border border-base-300 rounded-lg select-all"
              spellcheck="false"
            />
          </div>

          <!-- Bottom Actions & Meta Information -->
          <div class="flex flex-wrap items-center justify-between gap-3 pt-4 border-t border-base-300/60">
            <div class="flex flex-wrap items-center gap-2 text-xs font-mono opacity-70">
              <span class="badge badge-sm badge-ghost">
                {{ settings.source === 'saved' ? uiText('已保存配置', 'Saved config') : uiText('默认配置', 'Default config') }}
              </span>
              <span>revision {{ settings.revision }}</span>
              <span>·</span>
              <span>{{ settings.updated_at || '—' }}</span>
            </div>

            <div class="flex flex-wrap items-center justify-end gap-2 ml-auto w-full sm:w-auto">
              <!-- Preview YAML Button -->
              <button
                type="button"
                class="btn btn-sm btn-ghost border border-base-300 flex-1 sm:flex-none h-auto min-h-9 whitespace-normal"
                data-testid="dns-preview-btn"
                :disabled="busy || hasValidationErrors || hasPendingListInputs"
                @click="runWithFocus(preview, '[data-testid=dns-preview-yaml]')"
              >
                <span v-if="previewing" class="loading loading-spinner loading-xs mr-1" />
                <EyeIcon v-else class="w-4 h-4 mr-1 text-base-content/70" />
                {{ previewing ? uiText('正在生成…', 'Generating…') : uiText('预览 YAML', 'Preview YAML') }}
              </button>

              <!-- Validate and Save Button -->
              <button
                type="button"
                class="btn btn-sm btn-primary flex-1 sm:flex-none h-auto min-h-9 whitespace-normal"
                data-testid="dns-save"
                :disabled="busy || saveConflict || (!saveNeedsConfirmation && (!dirty || hasValidationErrors || hasPendingListInputs))"
                @click="runWithFocus(save, '[data-testid=dns-changes]')"
              >
                <span v-if="saving" class="loading loading-spinner loading-xs mr-1" />
                {{ saving ? (saveNeedsConfirmation ? uiText('正在确认…', 'Confirming…') : uiText('校验并保存…', 'Validating & saving…')) : saveNeedsConfirmation ? uiText('确认保存结果', 'Confirm save result') : uiText('校验并保存', 'Validate & Save') }}
              </button>
            </div>
          </div>
        </div>
      </section>
    </template>
  </section>
</template>
