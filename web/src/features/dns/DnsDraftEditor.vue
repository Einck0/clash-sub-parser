<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { uiText } from '../../locales/redesign'
import type { UseDnsDraftReturn } from './useDnsDraft'
import { DNS_COMMON_FIELDS, DNS_RESOLVER_FIELDS, DNS_BEHAVIOR_FIELDS, DNS_ADVANCED_GROUPS, getUnknownKeys, matchesDnsField } from './dnsFields'
import DnsFieldControl from './DnsFieldControl.vue'

const props = defineProps<{ state: UseDnsDraftReturn }>()
const {
  raw, draft, mode, busy, fieldErrors, invalidMappingInputs, pendingListInputs,
  hasPendingListInputs, localDocument, setPendingListInput, onRawInput, switchMode,
} = props.state
const editor = ref<HTMLElement | null>(null)
const fieldSearch = ref('')
const commonSections = [
  { id: 'resolvers', titleZh: '解析服务器', titleEn: 'Resolvers', fields: DNS_RESOLVER_FIELDS },
  { id: 'behavior', titleZh: '解析方式', titleEn: 'Resolution behavior', fields: DNS_BEHAVIOR_FIELDS },
]
const unknownKeys = computed(() => getUnknownKeys(draft.value))
const pendingFields = computed(() => DNS_COMMON_FIELDS.filter(field => pendingListInputs.value[field.key]?.trim()))
const matchingFieldCount = computed(() => [...DNS_COMMON_FIELDS, ...DNS_ADVANCED_GROUPS.flatMap(group => group.fields)]
  .filter(field => matchesDnsField(field, fieldSearch.value)).length)
const fieldActions = {
  'pending-list-input': props.state.setPendingListInput,
  'update-list': props.state.setListText,
  'add-list-item': props.state.addListItem,
  'remove-list-item': props.state.removeListItem,
  'move-list-item': props.state.moveListItem,
  'paste-list-items': props.state.pasteListItems,
  'update-scalar': props.state.setString,
  'update-bool': props.state.setBool,
  'update-yaml': props.state.setYamlMappingText,
  'remove-key': props.state.removeKey,
}
async function reviewPendingEntries() {
  if (mode.value === 'visual') fieldSearch.value = ''
  await nextTick()
  const firstKey = Object.keys(pendingListInputs.value).find(key => pendingListInputs.value[key].trim())
  const inputs = editor.value?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>('[data-pending-field]')
  Array.from(inputs || []).find(input => input.dataset.pendingField === firstKey)?.focus()
}
async function clearPendingEntry(key: string) {
  setPendingListInput(key, '')
  await nextTick()
  const target = editor.value?.querySelector<HTMLElement>('[data-testid="dns-raw-pending-inputs"] [data-pending-field]')
    || editor.value?.querySelector<HTMLElement>('[data-testid="dns-raw-editor"]')
  target?.focus({ preventScroll: true })
}
async function onModeKey(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const next = event.key === 'Home' ? 'visual' : event.key === 'End' ? 'raw' : mode.value === 'visual' ? 'raw' : 'visual'
  await switchMode(next)
  await nextTick()
  editor.value?.querySelector<HTMLButtonElement>(`[data-testid="dns-${mode.value}-tab"]`)?.focus()
}
</script>

<template>
  <section ref="editor" class="min-w-0 space-y-4" :aria-label="uiText('编辑 DNS 草稿', 'Edit DNS draft')" data-testid="dns-draft-editor">
    <div v-if="hasPendingListInputs" role="status" class="alert alert-warning text-sm flex flex-wrap" data-testid="dns-pending-inputs">
      <span>{{ uiText('有尚未添加的地址。先添加或清空，再校验、保存。', 'Some addresses have not been added. Add or clear them before validating or saving.') }}</span>
      <button type="button" class="btn btn-sm btn-ghost" data-testid="dns-review-pending" @click="reviewPendingEntries">{{ uiText('查看待添加内容', 'Review pending entries') }}</button>
    </div>
    <div class="csp-section space-y-3">
      <div class="flex flex-wrap items-end justify-between gap-3">
        <div class="csp-tabs" role="tablist" :aria-label="uiText('DNS 编辑方式', 'DNS editor mode')" @keydown="onModeKey">
          <button id="dns-visual-tab" type="button" role="tab" aria-controls="dns-visual-panel" :aria-selected="mode === 'visual'" :tabindex="mode === 'visual' ? 0 : -1" class="btn btn-sm" :class="mode === 'visual' ? 'btn-primary' : 'btn-ghost'" data-testid="dns-visual-tab" :disabled="busy" @click="switchMode('visual')">{{ uiText('可视编辑', 'Visual editor') }}</button>
          <button id="dns-raw-tab" type="button" role="tab" aria-controls="dns-raw-panel" :aria-selected="mode === 'raw'" :tabindex="mode === 'raw' ? 0 : -1" class="btn btn-sm" :class="mode === 'raw' ? 'btn-primary' : 'btn-ghost'" data-testid="dns-raw-tab" :disabled="busy" @click="switchMode('raw')">YAML</button>
        </div>
        <label v-if="mode === 'visual'" class="flex flex-col gap-1 text-xs w-full sm:w-72">{{ uiText('查找配置项', 'Find a setting') }}<input v-model="fieldSearch" type="search" class="input input-sm w-full" data-testid="dns-field-search" :placeholder="uiText('名称、地址类型或用途', 'Name, address type or purpose')" /></label>
      </div>
      <p id="dns-draft-help" class="text-xs text-base-content/70">{{ uiText('两种编辑方式使用同一份草稿。校验和保存会规范化 YAML，注释与排版可能变化；未覆盖的配置项仍保留。', 'Both editors share one draft. Validation and saving normalize YAML, so comments and formatting may change; additional configuration keys are retained.') }}</p>
    </div>
    <div v-if="mode === 'raw' && hasPendingListInputs" class="csp-section space-y-3" data-testid="dns-raw-pending-inputs" role="group" :aria-label="uiText('待添加的 DNS 条目', 'Pending DNS entries')">
      <div v-for="field in pendingFields" :key="field.key" class="space-y-1">
        <label :for="`dns-pending-${field.key}`" class="text-sm">{{ uiText(field.labelZh, field.labelEn) }} · {{ uiText('待添加', 'Not yet added') }}</label>
        <textarea :id="`dns-pending-${field.key}`" :value="pendingListInputs[field.key]" rows="2" class="textarea textarea-bordered w-full" :disabled="busy" :data-pending-field="field.key" :data-testid="`dns-pending-input-${field.key}`" @input="setPendingListInput(field.key, ($event.target as HTMLTextAreaElement).value)" />
        <button type="button" class="btn btn-sm btn-ghost" :disabled="busy" :data-testid="`dns-clear-pending-${field.key}`" :aria-label="uiText('清空待添加条目：', 'Clear pending entries: ') + uiText(field.labelZh, field.labelEn)" @click="clearPendingEntry(field.key)">{{ uiText('清空', 'Clear') }}</button>
      </div>
    </div>
    <div v-if="mode === 'visual'" id="dns-visual-panel" role="tabpanel" aria-labelledby="dns-visual-tab" aria-describedby="dns-draft-help" class="space-y-5" data-testid="dns-visual-panel">
      <p v-if="fieldSearch && !matchingFieldCount" class="text-sm text-base-content/70" data-testid="dns-field-search-empty">{{ uiText('没有匹配项，请更换关键词。', 'No matching settings. Try another search.') }}</p>
      <div v-show="DNS_COMMON_FIELDS.some(field => matchesDnsField(field, fieldSearch) || fieldErrors[field.key])" class="space-y-5" data-testid="dns-common-section">
        <section v-for="section in commonSections" :key="section.id" v-show="section.fields.some(field => matchesDnsField(field, fieldSearch) || fieldErrors[field.key])" class="csp-section min-w-0 space-y-4" :data-testid="`dns-${section.id}-section`">
          <h2 class="csp-section-title">{{ uiText(section.titleZh, section.titleEn) }}</h2>
          <div class="grid grid-cols-1 xl:grid-cols-2 gap-5 min-w-0">
            <template v-for="field in section.fields" :key="field.key">
              <DnsFieldControl v-show="matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key])" :field="field" :draft="draft" :field-error="fieldErrors[field.key]" :invalid-mapping-input="invalidMappingInputs[field.key]" :pending-list-input="pendingListInputs[field.key]" :disabled="busy" v-on="fieldActions" />
            </template>
          </div>
        </section>
      </div>
      <section class="space-y-3" data-testid="dns-advanced-section">
        <details v-for="group in DNS_ADVANCED_GROUPS" :key="group.id" class="csp-section" :open="!!fieldSearch || group.fields.some(field => Boolean(fieldErrors[field.key]))">
          <summary class="cursor-pointer text-sm font-semibold" :data-testid="`dns-group-toggle-${group.id}`">{{ uiText(group.titleZh, group.titleEn) }}</summary>
          <div class="grid grid-cols-1 xl:grid-cols-2 gap-5 pt-4" :data-testid="`dns-group-content-${group.id}`">
            <template v-for="field in group.fields" :key="field.key">
              <DnsFieldControl v-show="matchesDnsField(field, fieldSearch) || Boolean(fieldErrors[field.key])" :field="field" :draft="draft" :field-error="fieldErrors[field.key]" :invalid-mapping-input="invalidMappingInputs[field.key]" :pending-list-input="pendingListInputs[field.key]" :disabled="busy" v-on="fieldActions" />
            </template>
          </div>
        </details>
      </section>
      <p v-if="unknownKeys.length" data-testid="dns-unknown-keys" class="text-xs text-base-content/70 break-words">{{ uiText('其他配置项已保留，可在 YAML 中编辑：', 'Additional settings are preserved. Edit them in YAML: ') }}{{ unknownKeys.join(', ') }}</p>
    </div>
    <div v-else id="dns-raw-panel" role="tabpanel" aria-labelledby="dns-raw-tab" data-testid="dns-raw-panel" class="csp-section space-y-3">
      <label for="dns-raw-editor" class="text-sm font-medium">{{ uiText('DNS 配置（YAML）', 'DNS configuration (YAML)') }}</label>
      <textarea id="dns-raw-editor" :value="raw" :disabled="busy" class="textarea w-full min-h-[28rem] font-mono text-sm leading-relaxed" spellcheck="false" data-testid="dns-raw-editor" aria-describedby="dns-draft-help dns-raw-error" :aria-invalid="!!localDocument.error" @input="onRawInput(($event.target as HTMLTextAreaElement).value)" />
      <p id="dns-raw-error" v-show="localDocument.error" role="alert" class="text-error text-sm whitespace-pre-wrap [overflow-wrap:anywhere]">{{ localDocument.error }}</p>
    </div>
  </section>
</template>
