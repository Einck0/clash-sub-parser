<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { confirmDiscard, useDraft } from '@/draft'
import { t, locale } from '@/locale'
import { Notice, PageHeader } from '@/ui'
import { bytes, same, type Value } from './document'
import { createEditor } from './editor'
import { fields, sections, type Area } from './fields'
import { stateLabel } from './evidence'
import Control from './Control.vue'
import Inspection from './Inspection.vue'
import Resolve from './Resolve.vue'
import DnsModes from './DnsModes.vue'
import FilterList from './FilterList.vue'
import { filterKey, modeKey, resolutionKey, isList } from './filter'

const route = useRoute()
const router = useRouter()
const {
  base, raw, enabled, preview, conflict, sending, pending, conflictPending, committed, confirmed,
  busy, validating, locked, dirty, doc, issue, error, mismatch: tooLarge, delta, load, reset, patch,
  validate, save, merge, readBack, invalidate, unchanged, resumeEditing, matched, findings, filterError,
} = createEditor()
useDraft(() => dirty.value)
onScopeDispose(invalidate)
const area = ref<Area>('fake')
const filterList = computed(() => doc.value?.get(filterKey))
const hasEntries = computed(() => isList(filterList.value) && filterList.value.length > 0)
const blocked = computed(() => locked.value || !!issue.value || !!filterError.value || validating.value)
const labels = computed(sections)
const groups = computed(fields)
const fallback = computed(() => doc.value?.get('fallback-filter'))
const malformedFallback = computed(() => fallback.value !== undefined && !(fallback.value instanceof Map))
const visible = computed(() => {
  if (area.value === 'yaml') return []
  return groups.value[area.value].filter(field => !malformedFallback.value || !field.key.startsWith('fallback-filter.'))
})
const inspection = computed(() => route.query.inspect === '1')
const savedStatus = computed(() => {
  if (sending.value) return t('正在保存…', 'Saving…')
  if (committed.value) return t('已提交，待确认', 'Submitted, unconfirmed')
  if (pending.value) return t('保存结果待核实', 'Save outcome unknown')
  if (matched.value) return t('远端配置一致', 'Remote settings match')
  if (conflict.value || conflictPending.value) return t('版本冲突', 'Conflict')
  if (dirty.value) return t('未保存', 'Unsaved')
  return base.value?.source === 'default' ? t('尚未保存', 'Not yet saved') : t('已保存', 'Saved')
})
const check = computed(() => preview.value?.probe ?? (!dirty.value ? base.value?.probe : undefined))
const known = computed(() => new Set(['enable', 'fallback-filter', resolutionKey, modeKey, filterKey, ...Object.values(groups.value).flat().map(f => f.key)]))
const extras = computed(() => Array.from(doc.value?.keys() ?? []).filter(key => !known.value.has(key)))
const mismatch = computed(() => doc.value?.has('enable') && doc.value.get('enable') !== enabled.value)

function valueAt(path: string) {
  const [top, sub] = path.split('.')
  const value = doc.value?.get(top)
  if (!sub) return value
  return value instanceof Map ? value.get(sub) : value
}
function update(path: string, value?: Value) {
  const [top, sub] = path.split('.')
  if (!sub) return patch(top, value)
  const parent = doc.value?.get(top)
  if (parent !== undefined && !(parent instanceof Map)) return
  const map = new Map(parent)
  if (value === undefined) map.delete(sub)
  else map.set(sub, value)
  patch(top, map.size ? map : undefined)
}

let destination = 0
async function switchArea(target: Area, key?: string) {
  const id = ++destination
  if (target !== 'yaml' && issue.value) return
  if (target !== 'yaml' && area.value === 'yaml' && dirty.value && !filterError.value && (!preview.value || tooLarge.value)) {
    if (!(await validate()) || id !== destination) return
  }
  if (inspection.value) await closeInspection()
  area.value = target
  if (key) {
    await nextTick()
    const element = document.getElementById(target === 'yaml' ? 'dns-yaml' : `dns-${key}`)
    element?.focus()
    element?.scrollIntoView?.({ block: 'center' })
  }
}
function selectMode(key: string, value?: string) {
  if (locked.value || !doc.value || issue.value) return
  patch(key, value)
  if (key === modeKey) switchArea('fake')
}
function locate(key: string) {
  if ([resolutionKey, modeKey, filterKey].includes(key) && doc.value) return switchArea('fake', key)
  if (key === 'fallback-filter' && malformedFallback.value) return switchArea('yaml', 'raw_yaml')
  for (const [name, group] of Object.entries(groups.value)) {
    const field = group.find(f => f.key === key || f.key.startsWith(key + '.'))
    if (field && doc.value && !issue.value) return switchArea(name as Area, field.key)
  }
  return switchArea('yaml', 'raw_yaml')
}
async function openInspection() {
  await router.push({ query: { ...route.query, inspect: '1' } })
}
async function closeInspection() {
  await router.replace({ query: { ...route.query, inspect: undefined } })
}
let lastScroll = 0
watch(inspection, async showing => {
  if (showing) lastScroll = window.scrollY
  await nextTick()
  document.getElementById(showing ? 'dns-inspection' : 'dns-inspect-open')?.focus({ preventScroll: true })
  window.scrollTo(0, showing ? 0 : lastScroll)
})
watch(conflict, (value, previous) => {
  if (value) window.scrollTo(0, 0)
  else if (previous && [filterKey, modeKey, resolutionKey].some(key =>
    !same(previous.baseline.get(key), previous.latest.get(key)) || !same(previous.baseline.get(key), previous.local.get(key)))) {
    area.value = 'fake'
    if (inspection.value) closeInspection()
  }
})
watch(issue, value => { if (value) area.value = 'yaml' })
onMounted(load)
</script>

<template>
  <div class="stack dns">
    <PageHeader title="DNS" :description="t('全局解析配置', 'Global resolver settings')">
      <template v-if="base && !conflict">
        <button v-if="dirty" :disabled="locked" @click="confirmDiscard() && reset()">{{ t('放弃更改', 'Discard changes') }}</button>
        <button v-if="!dirty" :disabled="locked || validating" @click="load">{{ t('刷新', 'Refresh') }}</button>
        <button :disabled="blocked" @click="validate">{{ validating ? t('校验中…', 'Validating…') : t('校验', 'Validate') }}</button>
        <button class="primary" :disabled="blocked || !!tooLarge || (!dirty && base.source === 'saved')" @click="save">
          {{ busy ? t('处理中…', 'Working…') : t('保存 DNS', 'Save DNS') }}
        </button>
      </template>
    </PageHeader>
    <template v-if="!base">
      <Notice v-if="error" tone="error" @retry="load">{{ error }}</Notice>
      <p v-else role="status">{{ t('正在读取全局配置…', 'Loading global settings…') }}</p>
    </template>
    <template v-else>
      <section class="csp-panel stack overview">
        <div class="status-band" :class="{ changed: dirty }">
          <label class="row">
            <input v-model="enabled" type="checkbox" role="switch" :disabled="locked" />
            {{ t('启用 DNS', 'Enable DNS') }}
          </label>
          <span class="mono">r{{ base.revision }}</span>
          <span>{{ base.source === 'default' ? t('系统默认', 'System default') : t('已存配置', 'Stored settings') }}</span>
          <time v-if="base.updated_at" :datetime="base.updated_at">{{ new Date(base.updated_at).toLocaleString(locale) }}</time>
          <strong role="status">
            <svg viewBox="0 0 20 20" aria-hidden="true">
              <circle cx="10" cy="10" r="8" />
              <path v-if="pending || conflict || conflictPending" d="M10 5v6m0 2v2" />
              <path v-else-if="dirty || base.source === 'default'" d="M10 5v5l3 2" />
              <path v-else d="m6 10 3 3 5-6" />
            </svg>{{ savedStatus }}
          </strong>
          <span>{{ t('探针', 'Probes') }} · {{ stateLabel(check) }}</span>
        </div>
        <DnsModes v-if="doc && !conflict" :enhanced="doc.get(resolutionKey)" :mode="doc.get(modeKey)" :enabled="enabled" :locked="locked || !!issue" :has-entries="hasEntries" @choose="selectMode" @yaml="switchArea('yaml', 'raw_yaml')" />
      </section>
      <Notice v-if="pending || conflictPending" tone="warning">
        <p v-if="committed">{{ t('已提交，待读回确认', 'Submitted, awaiting confirmation') }} r{{ committed.revision }}</p>
        <p v-else-if="conflictPending">{{ t('版本已变化，需读取最新配置。', 'Revision changed. Read the latest settings.') }}</p>
        <p v-else-if="unchanged">{{ t('远端仍是原版本，尚未观察到修改。可再次读取，或保留草稿继续编辑。再次保存时会重新校验并核对版本。', 'The original revision is still on the server. Read again or keep editing your draft. Saving again will revalidate it and check the revision.') }}</p>
        <p v-else>{{ t('未收到有效保存回执。草稿已保留，核实远端配置前不能编辑或再次保存。', 'No valid save receipt. Your draft is safe. Check the remote settings before editing or saving again.') }}</p>
        <p v-if="error">{{ error }}</p>
        <div class="row">
          <button class="ghost" :disabled="busy" @click="readBack">{{ busy ? t('正在读取…', 'Reading…') : t('重新读取', 'Read again') }}</button>
          <button v-if="unchanged" class="ghost" :disabled="busy" @click="resumeEditing">{{ t('保留草稿继续编辑', 'Keep draft and edit') }}</button>
        </div>
      </Notice>
      <Notice v-else-if="error" tone="error">{{ error }}</Notice>
      <Notice v-else-if="confirmed" tone="success">{{ t('已保存并读回。请在 Mihomo 预览中核对，客户端更新订阅后使用。', 'Saved and read back. Check the Mihomo preview, then refresh the subscription in your client.') }}</Notice>
      <Notice v-else-if="matched" tone="success">{{ t('已核实远端配置与修改一致。未收到有效回执，无法确认写入者。请在 Mihomo 预览中核对，客户端更新订阅后使用。', 'Remote settings match your changes. Without a valid receipt, we cannot tell who saved them. Check the Mihomo preview and refresh the subscription in your client.') }}</Notice>
      <Notice v-else-if="issue" tone="error">{{ issue }}</Notice>
      <Notice v-else-if="filterError" tone="error">
        {{ t('Fake-IP 过滤', 'Fake-IP filter') }} · {{ filterError }}
        <button class="ghost" @click="locate(filterKey)">{{ t('检查条目', 'Review entries') }}</button>
      </Notice>
      <Notice v-else-if="area === 'yaml' && findings.some(row => row.message)" tone="warning">
        {{ findings.find(row => row.message)?.message }}
        <button class="ghost" @click="locate(filterKey)">{{ t('查看全部条目', 'Review all entries') }}</button>
      </Notice>
      <Notice v-else-if="preview && ['unsupported','invalid','unavailable'].includes(preview.probe.state)" tone="warning">
        {{ t('文档校验通过，但探针计划存在问题。可保存，请先核对作用范围。', 'Document valid, but the probe plan has issues. Review the scope before saving.') }}
      </Notice>
      <Notice v-else-if="preview" tone="success">{{ t('当前草稿已通过服务端文档校验。探针适用性请查看检查区。', 'The server validated this draft. Check probe compatibility separately.') }}</Notice>
      <Resolve v-if="conflict" :data="conflict" :revision="base.revision" @merge="merge" />
      <div v-else class="layout" :class="{ inspecting: inspection }">
        <section class="stack edit csp-panel">
          <button id="dns-inspect-open" class="mobile" @click="openInspection">{{ t('查看作用范围与验证', 'Inspect scope and validation') }} ({{ delta.length }})</button>
          <nav :aria-label="t('DNS 分区', 'DNS sections')">
            <button v-for="(label, key) in labels" :key="key" class="ghost" :aria-pressed="area === key" :disabled="key !== 'yaml' && (!!issue || locked || validating)" @click="switchArea(key)">{{ label }}</button>
          </nav>
          <h2 v-if="area !== 'fake'">{{ labels[area] }}</h2>
          <fieldset :disabled="locked" class="stack" :aria-label="labels[area]">
            <FilterList v-if="area === 'fake'" :mode="doc?.get(modeKey)" :list="filterList" :locked="locked" :findings="findings" @change="patch(filterKey, $event)" @yaml="switchArea('yaml', 'raw_yaml')" />
            <template v-else-if="area === 'yaml'">
              <p class="muted">{{ t('仅编辑 DNS 映射。启用状态以上方开关为准。切换到表单前将校验草稿；表单编辑会重新排版 YAML。', 'Edit a single DNS mapping. The switch above controls enable. Returning to forms validates the draft; form edits reformat YAML.') }}</p>
              <Notice v-if="mismatch" tone="warning">{{ t('原文 enable 将被开关覆盖为', 'The switch overrides enable with') }} {{ enabled }}.</Notice>
              <label class="field" for="dns-yaml">
                <span class="row">{{ t('原文', 'Source') }} <span class="mono muted">{{ bytes(raw) }} / 65536 B</span></span>
                <textarea id="dns-yaml" v-model="raw" class="mono" :aria-invalid="!!issue" rows="17" autocomplete="off" autocapitalize="off" spellcheck="false" />
              </label>
              <p v-if="extras.length">{{ t('其他顶级字段', 'Other top-level fields') }}: <code>{{ extras.join(', ') }}</code></p>
              <h3>{{ t('规范化预览', 'Normalized preview') }}</h3>
              <pre v-if="preview" tabindex="0">{{ preview.raw_yaml }}</pre>
              <p v-else class="muted">{{ t('校验通过后显示服务端规范化结果。', 'Validate to see the server-normalized document.') }}</p>
              <div class="row"><button :disabled="blocked" @click="validate">{{ t('校验并预览', 'Validate and preview') }}</button></div>
            </template>
            <template v-else>
              <p v-if="area === 'basic'" class="muted">{{ t('未指定的选项不写入文档。关闭 DNS 会保留其余配置。', 'Unspecified options are omitted. Disabling DNS retains your configuration.') }}</p>
              <p v-if="area === 'upstreams'" class="muted">{{ t('按用途维护有序列表。粘贴多行会保留当前值，并在后面逐行追加。', 'Keep each group in order. Multiline paste appends entries after the current value.') }}</p>
              <p v-if="area === 'policies'" class="muted">{{ t('重叠策略的顺序会影响解析。每条映射可用单值或有序列表。', 'Order matters for overlapping policies. Use a single value or an ordered list per entry.') }}</p>
              <p v-if="area === 'filters'" class="muted">{{ t('回退上游在“上游服务器”中设置。探针使用回退时要求 geoip 明确为否。', 'Set fallback servers in Upstreams. Probes require explicit geoip: false for fallback.') }}</p>
              <Notice v-if="area === 'filters' && malformedFallback" tone="error">
                {{ t('fallback-filter 必须是映射。请在 YAML 中修正。', 'Fix fallback-filter in YAML. It must be a mapping.') }}
                <button @click="switchArea('yaml')">{{ labels.yaml }}</button>
              </Notice>
              <div v-if="area !== 'basic'" class="row shortcuts">
                <button v-for="field in visible.filter(f => ['list','map'].includes(f.type))" :key="field.key" class="ghost" @click="locate(field.key)">{{ field.label }}</button>
              </div>
              <div class="grid">
                <Control v-for="field in visible" :key="field.key" :field="field" :value="valueAt(field.key)" @change="update(field.key, $event)" @yaml="switchArea('yaml')" />
              </div>
            </template>
          </fieldset>
        </section>
        <aside id="dns-inspection" tabindex="-1" class="stack csp-panel">
          <button v-if="inspection" @click="closeInspection">{{ t('返回编辑', 'Back to editor') }}</button>
          <Inspection :saved="base.probe" :draft="preview?.probe" :enabled="enabled" :dirty="dirty" :changes="delta" @locate="locate" />
        </aside>
      </div>
    </template>
  </div>
</template>

<style scoped>
.dns { overflow-wrap:anywhere; font-variant-numeric:tabular-nums }
.overview { gap:12px }
.overview,.edit { border-radius:16px }
.status-band { display:flex; align-items:center; flex-wrap:wrap; gap:4px 16px; padding-bottom:8px; border-bottom:1px solid var(--line); color:var(--muted) }
.status-band label { color:var(--text); font-size:1.0625rem; font-weight:650 }
.status-band strong { display:flex; gap:6px; align-items:center; margin-inline-start:auto; color:var(--text) }
.status-band svg { width:18px; height:18px; stroke:currentColor; fill:none; stroke-width:1.7 }
.status-band.changed strong { color:var(--warning) }
.status-band label { min-height:44px }
.layout { display:grid; grid-template-columns:minmax(0,1fr) minmax(17rem,28%); gap:16px; align-items:start }
fieldset { margin:0; padding:0; min-width:0; border:0 }
nav { display:flex; flex-wrap:wrap; gap:4px; padding-bottom:12px; border-bottom:1px solid var(--line) }
nav button { padding-inline:8px; flex:auto; justify-content:center; color:var(--muted); min-height:44px }
nav button[aria-pressed='true'] { font-weight:650 }
.shortcuts { gap:0 }
aside { background:var(--surface); padding:16px; max-height:calc(100dvh - 5rem); overflow:auto; scrollbar-gutter:stable; position:sticky; top:4rem }
textarea { width:100%; resize:vertical; white-space:pre-wrap; overflow-wrap:anywhere; line-height:1.55; tab-size:2 }
pre { max-height:24rem; overflow:auto; background:var(--surface); padding:16px }
.mobile { display:none }
@media (max-width:959px) {
  .layout { grid-template-columns:minmax(0,1fr) }
  .mobile { display:flex; justify-content:space-between }
  .inspecting .edit, .layout:not(.inspecting) aside { display:none }
  aside { position:static; max-height:none; overflow:visible; padding:12px }
}
@media (max-width:671px) {
  nav button { flex:1 1 45%; padding-inline:8px }
  .status-band strong { margin-inline-start:0 }
}
@media (max-height:480px) {
  aside { position:static; max-height:none; overflow:visible }
}
</style>
