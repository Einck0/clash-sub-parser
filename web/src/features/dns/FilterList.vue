<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { t } from '@/locale'
import { format, type Value } from './document'
import { isList, isOption, modes, serialize, splitRule, types, type Finding, type Rule } from './filter'
import OrderActions from './OrderActions.vue'

const props = defineProps<{ mode?: Value; list?: Value; locked: boolean; findings: Finding[] }>()
const emit = defineEmits<{ change: [list?: string[]]; yaml: [] }>()
const rules = computed(() => props.mode === 'rule')
const items = computed(() => isList(props.list) ? props.list : [])
const label = computed(() => rules.value ? t('规则', 'Rule') : t('条目', 'Entry'))
const add = ref<HTMLButtonElement>()
let nextId = 0
function identity() { return { id: ++nextId, raw: false } }
// Only UI identity and presentation live here. Every keystroke patches the document.
const ids = ref(items.value.map(identity))
const dragging = ref<number>()
const target = ref<number>()
const moving = ref<number>()
const position = ref<number | string>('')
const destinationValid = computed(() => typeof position.value === 'number' && Number.isInteger(position.value) && position.value >= 1 && position.value <= items.value.length)
const rows = computed(() => items.value.map((line, i) => ({
  ...ids.value[i], line, rule: rules.value ? splitRule(line) : undefined, issue: props.findings[i],
})))
watch(items, value => {
  if (ids.value.length !== value.length) ids.value = value.map(identity)
})
watch(() => [props.mode, props.locked], () => { moving.value = undefined; endDrag() })
function focus(index: number, control = 'editor') {
  const id = ids.value[index]?.id
  nextTick(() => (document.getElementById(`filter-${id}-${control}`) ?? add.value)?.focus())
}
function edit(index: number, value: string) {
  if (props.locked) return
  const list = items.value.slice()
  list[index] = value
  emit('change', list)
}
function update(index: number, rule: Rule | undefined, field: keyof Rule, event: Event) {
  if (!rule || props.locked) return
  const value = (event.target as HTMLInputElement).value
  const line = serialize({ ...rule, [field]: value })
  if (!splitRule(line)) {
    ids.value[index].raw = true
    focus(index)
  }
  edit(index, line)
}
function insert(index: number, lines: string[], replaceEmpty = false) {
  if (props.locked || !lines.length) return
  const list = items.value.slice()
  list.splice(index, replaceEmpty ? 1 : 0, ...lines)
  ids.value.splice(index, replaceEmpty ? 1 : 0, ...lines.map(identity))
  emit('change', list)
  focus(index)
}
function paste(event: ClipboardEvent, index: number) {
  const text = event.clipboardData?.getData('text/plain')
  if (text === undefined || (text.trim() && !/[\r\n]/.test(text))) return
  event.preventDefault()
  const lines = text.split(/[\r\n]+/).filter(line => line.trim())
  const empty = !items.value[index] || (rules.value && items.value[index] === 'DOMAIN,,real-ip')
  insert(empty ? index : index + 1, lines, empty)
}
function remove(index: number) {
  if (props.locked) return
  const list = items.value.slice()
  list.splice(index, 1)
  ids.value.splice(index, 1)
  moving.value = undefined
  emit('change', list)
  focus(Math.min(index, list.length - 1))
}
function move(index: number, to: number) {
  if (props.locked || !Number.isInteger(to) || index < 0 || index >= items.value.length || to < 0 || to >= items.value.length) return
  moving.value = undefined
  if (to !== index) {
    const list = items.value.slice()
    list.splice(to, 0, ...list.splice(index, 1))
    ids.value.splice(to, 0, ...ids.value.splice(index, 1))
    emit('change', list)
  }
  focus(to)
}
function beginDrag(event: DragEvent, id: number) {
  if (props.locked || !event.dataTransfer) return event.preventDefault()
  event.dataTransfer.effectAllowed = 'move'
  event.dataTransfer.setData('application/x-dns-row', String(id))
  dragging.value = id
}
function over(event: DragEvent, index: number) {
  if (dragging.value === undefined) return
  event.preventDefault()
  target.value = index
}
function endDrag() { dragging.value = undefined; target.value = undefined }
function drop(event: DragEvent, index: number) {
  if (dragging.value === undefined) return
  event.preventDefault()
  move(ids.value.findIndex(row => row.id === dragging.value), index)
  endDrag()
}
</script>

<template>
  <section id="dns-fake-ip-filter" tabindex="-1" class="stack filters">
    <div v-if="(mode !== undefined && !isOption(mode, modes)) || (list !== undefined && !isList(list))" class="stack">
      <p>{{ t('请在 YAML 中检查过滤模式和条目。fake-ip-filter 应为字符串列表。', 'Check the mode and entries in YAML. fake-ip-filter must be a list of strings.') }}</p>
      <pre v-if="list !== undefined">{{ format(list) }}</pre>
      <button @click="emit('yaml')">{{ t('前往 YAML 修正', 'Fix in YAML') }}</button>
    </div>
    <template v-else>
      <div class="csp-head">
        <h2>{{ rules ? t('过滤规则', 'Filter rules') : t('域名条目', 'Domain patterns') }} <span class="muted">{{ list === undefined ? t('未指定', 'Unspecified') : items.length }}</span></h2>
        <div class="row">
          <button v-if="list === undefined" class="ghost" @click="emit('change', [])">{{ t('指定空列表', 'Set empty list') }}</button>
          <button v-else-if="!items.length" class="ghost" @click="emit('change')">{{ t('移除空列表', 'Unset list') }}</button>
          <button ref="add" @click="insert(items.length, [rules ? 'DOMAIN,,real-ip' : ''])">{{ rules ? t('添加规则', 'Add rule') : t('添加条目', 'Add entry') }}</button>
        </div>
      </div>
      <p :key="String(mode)" class="csp-changed" aria-live="polite">{{ rules ? t('从上往下匹配，首条命中即生效。每条规则单独决定返回哪类地址。', 'The first matching rule determines the address type.') : mode === 'whitelist' ? t('只有匹配列表的域名使用 Fake-IP。', 'Only matching domains use Fake-IP.') : t('匹配列表的域名返回真实 IP。', 'Matching domains receive real IPs.') }}</p>
      <p class="muted">{{ t('粘贴多行可批量插入。空白新行会被填入，已有条目会保留。', 'Paste multiple lines to fill a blank row or insert after an existing entry.') }}</p>
      <p v-if="!items.length" class="empty">{{ list === undefined ? t('未设置列表，客户端可能使用默认条目。', 'No list specified. The client may use defaults.') : t('列表为空。', 'This list is empty.') }}</p>
      <TransitionGroup v-else name="filter" tag="ol" class="csp-list">
        <li v-for="(row, i) in rows" :key="row.id" :class="{ destination: target === i }" @dragover="over($event, i)" @drop="drop($event, i)">
          <div class="line">
            <span class="handle muted" :draggable="!locked" :title="t('拖动排序', 'Drag to reorder')" @dragstart="beginDrag($event, row.id)" @dragend="endDrag">
              <svg viewBox="0 0 16 24" aria-hidden="true"><path d="M5 5h.1M11 5h.1M5 12h.1M11 12h.1M5 19h.1M11 19h.1" /></svg>
              {{ String(i + 1).padStart(2, '0') }}
            </span>
            <div class="inputs">
              <template v-if="row.rule && !row.raw">
                <select :aria-label="`${t('匹配类型', 'Match type')} ${i+1}`" :value="row.rule.type" @change="update(i, row.rule, 'type', $event)">
                  <option v-for="type in types" :key="type">{{ type }}</option>
                </select>
                <input v-if="row.rule.type !== 'MATCH'" :id="`filter-${row.id}-editor`" class="value" :value="row.rule.value" :aria-label="`${t('规则值', 'Rule value')} ${i+1}`" :aria-invalid="row.issue?.blocking" :aria-describedby="`filter-${row.id}-issue`" autocomplete="off" autocapitalize="off" spellcheck="false" @paste="paste($event, i)" @input="update(i, row.rule, 'value', $event)" />
                <span v-else class="value muted">{{ t('其余请求', 'All remaining queries') }}</span>
                <select :id="row.rule.type === 'MATCH' ? `filter-${row.id}-editor` : undefined" :value="row.rule.action" :aria-label="`${t('返回结果', 'Result')} ${i+1}`" @change="update(i, row.rule, 'action', $event)">
                  <option value="real-ip">{{ t('真实 IP', 'Real IP') }}</option><option value="fake-ip">Fake-IP</option>
                </select>
              </template>
              <textarea v-else :id="`filter-${row.id}-editor`" class="value mono" :rows="rules ? 2 : 1" :value="row.line" :aria-label="`${rules ? t('规则原文', 'Rule source') : t('域名条目', 'Pattern')} ${i+1}`" :aria-invalid="row.issue?.blocking" :aria-describedby="`filter-${row.id}-issue`" autocomplete="off" autocapitalize="off" spellcheck="false" @paste="paste($event, i)" @input="ids[i].raw = rules; edit(i, ($event.target as HTMLTextAreaElement).value)" />
            </div>
          </div>
          <p v-if="row.rule?.type === 'RULE-SET'" class="muted">{{ t('需要已有且适配的 domain 或 classical 规则提供者，未检查其可用性。', 'Requires an existing compatible domain or classical provider. Availability is not checked.') }}</p>
          <p v-if="row.issue?.message" :id="`filter-${row.id}-issue`" :class="row.issue.blocking ? 'error' : 'warning'">{{ row.issue.message }}</p>
          <div class="actions">
            <button v-if="row.rule" class="ghost" :aria-label="`${row.raw ? t('表单', 'Form') : t('原文', 'Source')} ${i+1}`" @click="ids[i].raw = !row.raw; focus(i)">{{ row.raw ? t('表单', 'Form') : t('原文', 'Source') }}</button>
            <button :id="`filter-${row.id}-move`" class="ghost" :aria-label="`${t('移至位置', 'Move to position')} · ${label} ${i+1}`" :disabled="items.length < 2" @click="moving = row.id; position = i + 1; focus(i, 'position')">{{ t('移至', 'Move to') }}</button>
            <OrderActions :index="i" :count="items.length" :label="`${label} ${i+1}`" @move="move(i, $event)" @remove="remove(i)" />
          </div>
          <form v-if="moving === row.id" class="row" @submit.prevent="move(i, Number(position) - 1)" @keydown.esc.stop.prevent="moving = undefined; focus(i, 'move')">
            <label>{{ t('目标位置', 'Position') }} <input :id="`filter-${row.id}-position`" v-model.number="position" type="number" min="1" :max="items.length" step="1" required /></label>
            <button type="submit" :disabled="!destinationValid">{{ t('移动', 'Move') }}</button>
            <button type="button" @click="moving = undefined; focus(i, 'move')">{{ t('取消', 'Cancel') }}</button>
          </form>
        </li>
      </TransitionGroup>
    </template>
  </section>
</template>

<style scoped>
.filters { gap:8px; container-type:inline-size }
.filters ol { padding:0; margin:4px 0; list-style:none }
li { padding:12px; display:grid; grid-template-columns:minmax(0,1fr); gap:4px; scroll-margin-block:6rem }
li + li { border-top:1px solid var(--line) }
li:focus-within, .destination { background:var(--active); box-shadow:inset 3px 0 var(--accent) }
.destination { outline:2px dashed var(--accent); outline-offset:-3px }
.line { display:flex; align-items:start; gap:8px }
.handle { cursor:grab; min-height:44px; display:flex; align-items:center; gap:4px; user-select:none }
.handle svg { width:16px; height:24px; stroke:currentColor; stroke-width:3; stroke-linecap:round }
.inputs { display:flex; align-items:center; flex-wrap:wrap; flex:1; min-width:0; gap:8px }
.inputs .value { flex:1 1 10rem; min-width:0 }
.inputs select { width:auto; max-width:100% }
.inputs textarea { resize:vertical; line-height:1.5; min-height:44px; overflow-wrap:anywhere }
.actions { display:flex; flex-wrap:wrap; align-items:center; justify-content:flex-end }
.actions button { min-height:44px; padding-inline:8px }
.empty { padding:24px 0; color:var(--muted); border-top:1px solid var(--line) }
.error { color:var(--danger) }
.warning { color:var(--warning) }
form { justify-content:flex-end }
form input { width:6rem }
pre { white-space:pre-wrap; max-height:18rem; overflow:auto }
@media (prefers-reduced-motion:no-preference) { .filter-move { transition:transform var(--motion-enter) var(--ease-out) } }
@container (min-width:50rem) {
  li { grid-template-columns:minmax(0,1fr) auto; gap:4px 8px }
  li .actions { grid-column:2; grid-row:1; align-self:start }
  li p, li form { grid-column:1/-1 }
}
@container (max-width:25rem) { .inputs > * { flex:1 1 100% } li { padding:8px } }
</style>
