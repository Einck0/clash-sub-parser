<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import { t } from '@/locale'
import { confirmDiscard, useDraft } from '@/draft'
import { LongText, MultiSelect, Notice, Overlay, Pager, Toolbar } from '@/ui'
import { copyClient, invalidResponse, links, revoke, stateName, targetName, targets, validId, type Check, type Link } from './delivery'
import Findings from './Findings.vue'
import { useOperation } from './useOperation'

const route = useRoute(), router = useRouter()
const rows = ref<Link[]>([]), loaded = ref(false), stale = ref(false)
const dialog = ref<'new'|'rename'|'rotate-token'|'revoke'|'check'>()
const selected = ref<Link>(), report = ref<Check>()
const label = ref(''), target = ref('mihomo'), isDefault = ref(false)
const message = ref('')
const { busy, run, error, findings } = useOperation(() => {
  dialog.value = undefined; report.value = undefined; selected.value = undefined
  rows.value = []; loaded.value = false; message.value = ''
})
const states = computed(() => ['active','revoked'].map(value => ({value,label:stateName(value)})))
function array(key:string) {
  const field = route.query[key]
  return [...new Set((Array.isArray(field) ? field : [field]).filter((x): x is string => !!x))]
}
const selectedTargets = computed(() => array('target'))
const selectedStates = computed(() => array('state'))
const defaults = computed(() => String(route.query.default ?? ''))
const search = computed(() => String(route.query.name ?? ''))
const searchError = ref(false)
function find(event: Event) {
  const input = event.target as HTMLInputElement
  // A copied subscription URL must not become part of browser history.
  searchError.value = /:\/\/|[?&]token=|\bbearer\s/i.test(input.value)
  if (searchError.value) {
    input.value = search.value
    return
  }
  filter('name', input.value)
}
function filter(key: string, value: string | string[]) {
  void router.replace({query:{...route.query,[key]:value.length ? value : undefined,page:undefined}})
}
const filtered = computed(() => rows.value.filter(x =>
  (!selectedTargets.value.length || selectedTargets.value.includes(x.target)) &&
  (!selectedStates.value.length || selectedStates.value.includes(x.state)) &&
  (!defaults.value || String(x.is_default) === defaults.value) &&
  x.label.toLowerCase().includes(search.value.trim().toLowerCase())))
const page = computed(() => Math.min(Math.max(1,Math.ceil(filtered.value.length/20)),Math.max(1,Math.floor(Number(route.query.page)||1))))
const editing = computed(() => dialog.value==='rename' || dialog.value==='new')
const dirty = computed(() => editing.value && (label.value !== (selected.value?.label ?? '') || isDefault.value || target.value!=='mihomo'))
useDraft(() => dirty.value || busy.value && editing.value)
const titles = computed(() => ({new:t('新建实时链接','New live link'),rename:t('修改名称','Rename link'),check:t('生成检查','Generation check'),revoke:t('撤销链接','Revoke link'),'rotate-token':t('轮换凭据','Rotate credential')}))
async function read(signal: AbortSignal) {
  const result = await api.get<Link[]>(links,{signal})
  signal.throwIfAborted()
  if (!Array.isArray(result) || result.some(row => !row?.id || !validId(row.id) || typeof row.label !== 'string')) throw invalidResponse()
  rows.value = result
  loaded.value = true
  stale.value = false
}
function reload() { message.value = ''; void run(read) }
onMounted(reload)
function open(intent: typeof dialog.value, item?:Link) {
  selected.value = item
  label.value = item?.label ?? ''; target.value = 'mihomo'; isDefault.value = false
  message.value = ''; error.value = ''; dialog.value = intent
}
function close() {
  if (dirty.value && !confirmDiscard()) return
  dialog.value = undefined; error.value = ''; report.value = undefined
}
function submit() {
  const item = selected.value, intent = dialog.value
  void run(async signal => {
    if (intent === 'new') {
      await api.post(links,{target:target.value,label:label.value.trim(),is_default:isDefault.value},{signal})
    } else if (item && intent==='rename') {
      await api.patch(`${links}/${item.id}`,{label:label.value.trim()},{signal})
    } else if (item && intent==='rotate-token') {
      await api.post(`${links}/${item.id}/rotate-token`,undefined,{signal})
    } else if (item && intent==='revoke') await revoke(item.id,'link',signal)
    else return
    signal.throwIfAborted()
    dialog.value = undefined; stale.value = true
    message.value = t('操作已提交。若列表读取失败，只需重读。','Change accepted. If the list cannot refresh, retry reading only.')
    await read(signal)
  })
}
function check(item:Link) {
  message.value = ''
  void run(async signal => {
    const result = await api.post<Check>(`${links}/${item.id}/check`,undefined,{signal})
    signal.throwIfAborted()
    if (result?.id !== item.id || result.target !== item.target || typeof result.allowed !== 'boolean') throw invalidResponse()
    report.value = result; open('check',item)
  })
}
function copy(item:Link) {
  message.value = ''
  void run(async signal => {
    const response = await api.post<{id:string;target:string;token:string;path:string;public_base_url:string}>(`${links}/${item.id}/copy`,undefined,{signal})
    signal.throwIfAborted()
    if (response?.id !== item.id || response.target !== item.target || !response.token || typeof response.public_base_url !== 'string' ||
        response.path !== `/subscribe/v1/${item.id}?token=${encodeURIComponent(response.token)}`) throw invalidResponse()
    const copied = await copyClient(response.public_base_url,response.path)
    signal.throwIfAborted()
    if (copied) message.value = t('已复制专属实时链接，请妥善保管。','Dedicated live link copied. Keep it private.')
  })
}
</script>

<template>
  <section class="stack section">
    <div class="row"><h2>{{ t('实时订阅','Live subscriptions') }}</h2>
      <button class="primary" :disabled="busy || stale || !loaded" @click="open('new')">{{ t('新建链接','New link') }}</button>
      <button :disabled="busy" @click="reload">{{ t('刷新','Refresh') }}</button>
    </div>
    <Toolbar :count="selectedTargets.length + selectedStates.length + Number(!!defaults)">
      <label class="field">{{ t('按名称查找','Search by name') }}<input type="search" autocomplete="off" :value="search" @input="find" /></label>
      <template #filters>
        <MultiSelect :model-value="selectedTargets" :options="targets" :label="t('客户端','Clients')" @update:model-value="filter('target',$event)" />
        <MultiSelect :model-value="selectedStates" :options="states" :label="t('状态','Status')" @update:model-value="filter('state',$event)" />
        <label class="field">{{ t('默认链接','Default link') }}<select :value="defaults" @change="filter('default',($event.target as HTMLSelectElement).value)"><option value="">{{ t('全部','All') }}</option><option value="true">{{ t('是','Yes') }}</option><option value="false">{{ t('否','No') }}</option></select></label>
      </template>
    </Toolbar>
    <Notice v-if="searchError" tone="warning">{{ t('请只输入名称，不要粘贴链接或凭据。','Enter a name only, not a link or credential.') }}</Notice>
    <Notice v-if="message" tone="success">{{ message }}</Notice>
    <Notice v-if="error && !dialog" tone="error" @retry="reload">{{ error }}</Notice>
    <Findings v-if="!dialog && findings.length" :diagnostics="findings" />
    <p v-if="busy && !loaded" role="status">{{ t('正在读取…','Loading…') }}</p>
    <p v-else-if="loaded && !filtered.length">{{ rows.length ? t('没有匹配项，请调整筛选。','No matches. Adjust the filters.') : t('尚无实时链接。','No live links yet.') }}</p>
    <article v-for="item in filtered.slice((page-1)*20,page*20)" :key="item.id" :data-anchor="item.id" class="entry">
      <div class="field"><LongText :text="item.label || item.id" /><span class="muted">{{ targetName(item.target) }} · {{ stateName(item.state) }} {{ item.is_default ? t('· 默认','· Default') : '' }}</span></div>
      <div v-if="item.state==='active'" class="row">
        <button :disabled="busy || stale" @click="check(item)">{{ t('检查','Check') }}</button>
        <button :disabled="busy || stale" @click="copy(item)">{{ t('复制链接','Copy link') }}</button>
        <button :disabled="busy || stale" @click="open('rename',item)">{{ t('改名','Rename') }}</button>
        <button :disabled="busy || stale" @click="open('rotate-token',item)">{{ t('轮换','Rotate') }}</button>
        <button class="danger" :disabled="busy || stale" @click="open('revoke',item)">{{ t('撤销','Revoke') }}</button>
      </div>
      <span v-else>{{ item.revoked_at }}</span>
    </article>
    <Pager v-if="filtered.length" :page="page" :page-size="20" :total="filtered.length" @update:page="router.replace({query:{...route.query,page:$event}})" />
  </section>
  <Overlay :open="!!dialog" :title="dialog ? titles[dialog] : ''" :busy="busy" :kind="dialog==='check'?'drawer':'dialog'" @close="close">
    <div class="stack">
      <Notice v-if="error" tone="error">{{ error }}</Notice>
      <LongText v-if="selected" :text="selected.label || selected.id" />
      <template v-if="editing">
        <label class="field">{{ t('名称（不含凭据）','Name (no credentials)') }}<input v-model="label" :disabled="busy" /></label>
        <template v-if="dialog==='new'">
          <label class="field">{{ t('客户端','Client') }}<select v-model="target" :disabled="busy"><option v-for="opt in targets" :key="opt.value" :value="opt.value">{{ opt.label }}</option></select></label>
          <label class="row"><input v-model="isDefault" type="checkbox" :disabled="busy">{{ t('设为默认；该目标已有默认链接时复用，不更名。','Make default; reuse an existing default for this client without renaming it.') }}</label>
        </template>
      </template>
      <p v-if="dialog==='rotate-token'">{{ t('旧凭据立即失效。请重新复制此链接并更新所有使用它的客户端。','Old credentials immediately expire. Copy this link again and update every client using it.') }}</p>
      <p v-if="dialog==='revoke'">{{ t('此实时链接永久失效。其他实时链接和冻结发布不受影响。','This live link permanently stops working. Other links and frozen publications are unaffected.') }}</p>
      <template v-if="dialog==='check' && report">
        <Notice :tone="report.allowed?'success':'warning'">{{ report.allowed ? t('可以生成','Generation allowed') : t('生成受阻','Generation blocked') }}</Notice>
        <p>{{ report.as_of }} · {{ t('节点数','Nodes') }} {{ report.node_count ?? '—' }}</p>
        <LongText v-if="report.content_digest" :text="report.content_digest" />
        <Findings :diagnostics="report.diagnostics" />
      </template>
    </div>
    <template #footer>
      <button :disabled="busy" @click="close">{{ t('关闭','Close') }}</button>
      <button v-if="dialog && dialog!=='check'" :class="editing?'primary':'danger'" :disabled="busy" @click="submit">{{ titles[dialog] }}</button>
    </template>
  </Overlay>
</template>

<style scoped>
.entry { display:grid; grid-template-columns:minmax(0,1fr) minmax(0,2fr); gap:16px; align-items:center; padding-block:12px; border-top:1px solid var(--line) }
.entry .row { justify-content:end }
@media(max-width: 671px) { .entry { grid-template-columns:minmax(0,1fr) } .entry .row { justify-content:start } }
</style>
