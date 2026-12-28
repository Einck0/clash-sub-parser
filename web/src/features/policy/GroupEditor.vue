<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import { t } from '@/locale'
import { confirmDiscard, useDraft } from '@/draft'
import { backToList } from '@/router'
import { LongText, Notice, PageHeader, Pager } from '@/ui'
import { useRead } from '../probes/reads'
import { sources as subscriptions } from '../nodes/inventory'
import { base, cleanConditions, groupBody, groups, groupTypes, newGroup, previewBody, problem, typeName, type Condition, type GlobalFilter, type Group, type Preview } from './model'
import Conditions from './Conditions.vue'
import Sources from './Sources.vue'

const id = String(useRoute().params.id)
const router = useRouter()
const isGlobal = id === 'global'
const isNew = id === 'new'
const path = `${base}/global-node-filter`
const draft = ref<Group>()
const global = ref<GlobalFilter>()
const saved = ref('')
const saving = ref(false)
const failure = ref('')
const success = ref(false)
const preview = ref<Preview>()
const previewing = ref(false)
const target = ref('')
const page = ref(1)
const {data:subs,error:subError,refresh:retrySubs} = useRead(subscriptions)
function globalBody(filter:GlobalFilter) {
  return {empty_fallback_pass:filter.empty_fallback_pass ?? true, spec:{conditions:cleanConditions(filter.spec.conditions ?? [])}}
}
const snapshot = computed(() => JSON.stringify(isGlobal ? global.value : draft.value) ?? '')
const dirty = computed(() => !!saved.value && saved.value !== snapshot.value)
useDraft(() => dirty.value || saving.value)
const {data,busy,error,refresh} = useRead(async signal => {
  const [filter, all] = await Promise.all([
    api.get<GlobalFilter>(path,{signal}), isGlobal ? Promise.resolve([] as Group[]) : groups(signal),
  ])
  if (!filter?.spec || (filter.spec.conditions != null && !Array.isArray(filter.spec.conditions))) throw Error('invalid_filter')
  filter.spec.conditions ??= []
  filter.empty_fallback_pass ??= true
  const group = isGlobal || isNew ? newGroup() : await api.get<Group>(`${base}/groups/${encodeURIComponent(id)}`,{signal})
  if (!group || !Array.isArray(group.sources) || (!isGlobal && !isNew && (group.id !== id || !group.revision))) throw Error('invalid_group')
  if (isNew) group.position = all.reduce((max,g) => Math.max(max,g.position+1),0)
  for (const source of group.sources) if (source.filter_spec) source.filter_spec.conditions ??= []
  return {filter,group,all}
})
watch(data, result => {
  if (!result) return
  global.value = structuredClone(result.filter)
  draft.value = structuredClone(result.group)
  saved.value = snapshot.value
  failure.value = ''
  success.value = false
})
let request:AbortController | undefined
let disposed = false
function invalidate() {
  request?.abort()
  preview.value = undefined
  previewing.value = false
  failure.value = ''
  success.value = false
}
watch([snapshot,target],invalidate,{flush:'sync'})
onBeforeUnmount(() => { disposed = true; request?.abort() })
function reload() {
  if (saving.value || (dirty.value && !confirmDiscard())) return
  invalidate()
  void refresh()
}
function incomplete(row:Condition) {
  if (row.op === 'in' || row.op === 'not_in') return false
  if (!row.value?.trim()) return true
  if (row.op === 'lte') return !/^\d+$/.test(row.value) || Number(row.value) > (row.field === 'ip_risk_score' ? 100 : 60000)
  if (row.field === 'display_name') return new TextEncoder().encode(row.value.trim()).length > (row.op.includes('regex') ? 1024 : 255)
  return false
}
function invalidDraft(group:Group) {
  if (!group.name.trim()) return t('请填写组名。','Enter a group name.')
  if (!Number.isInteger(group.position) || group.position < 0) return t('组顺序必须为非负整数。','Position must be a non-negative integer.')
  if (group.group_type === 'urltest' && [group.urltest_interval,group.urltest_tolerance].some((n,i) => n != null && (!Number.isInteger(n) || n < 0 || n > (i ? 60000 : 86400)))) return t('请核对检测间隔和容差。','Check interval and tolerance.')
  const index = group.sources.findIndex(s => (s.kind === 'regex' && !s.pattern?.trim()) ||
    (['group_nodes','group_ref'].includes(s.kind) && !s.target_group_id) ||
    (s.kind === 'manual_node' && !s.node_logical_id) || s.filter_spec?.conditions?.some(incomplete))
  return index < 0 ? '' : t(`请补全第 ${index+1} 条来源。`,`Complete source ${index+1}.`)
}
async function runPreview() {
  if (!draft.value || busy.value || saving.value) return
  invalidate()
  failure.value = invalidDraft(draft.value)
  if (failure.value) return
  request = new AbortController()
  const signal = request.signal
  previewing.value = true
  try {
    const result = await api.post<Preview>(`${base}/groups/preview`,{...previewBody(draft.value),target:target.value || undefined},{signal})
    if (!signal.aborted) { preview.value = result; page.value = 1 }
  } catch (cause) { if (!signal.aborted) failure.value = problem(cause,data.value?.all) }
  finally { if (!signal.aborted) previewing.value = false }
}
async function save() {
  if (saving.value || !data.value || busy.value || !global.value || !draft.value) return
  invalidate()
  saving.value = true
  try {
    if (isGlobal) {
      if (global.value.spec.conditions.some(incomplete)) {
        failure.value = t('请补全名称、正则或数值条件。','Complete the name, regex or numeric conditions.')
        return
      }
      const original = globalBody(data.value.filter)
      const now = await api.get<GlobalFilter>(path)
      if (JSON.stringify(globalBody(now)) !== JSON.stringify(original)) {
        failure.value = t('全局条件已改变，草稿已保留。请核对后重新载入。','Global conditions changed. Check your draft before reloading.')
        return
      }
      if (disposed) return
      const result = await api.put<GlobalFilter>(path,globalBody(global.value))
      result.spec.conditions ??= []
      data.value.filter = result
      global.value = structuredClone(result)
    } else {
      failure.value = invalidDraft(draft.value)
      if (failure.value) return
      const body = groupBody(draft.value)
      const result = isNew ? await api.post<Group>(`${base}/groups`,body) : await api.patch<Group>(`${base}/groups/${encodeURIComponent(id)}`,body)
      if (disposed) return
      for (const source of result.sources) if (source.filter_spec) source.filter_spec.conditions ??= []
      draft.value = result
    }
    saved.value = snapshot.value
    success.value = true
    saving.value = false
    if (isNew) await router.replace({name:'policy-detail',params:{id:draft.value.id}})
  } catch (cause) { failure.value = problem(cause,data.value?.all) }
  finally { saving.value = false }
}
</script>
<template>
  <PageHeader :title="isGlobal ? t('全局节点条件','Global conditions') : isNew ? t('新建策略组','New policy group') : t('编辑策略组','Edit policy group')">
    <button :disabled="saving" @click="backToList()">{{ t('返回列表','Back to list') }}</button>
    <button :disabled="busy || saving" @click="reload">{{ t('重新载入','Reload') }}</button>
  </PageHeader>
  <Notice v-if="error" tone="error" @retry="reload">{{ error }}</Notice>
  <p v-if="busy" role="status">{{ data ? t('重新读取中…','Reloading…') : t('正在读取…','Loading…') }}</p>
  <Notice v-if="subError" tone="warning" @retry="retrySubs">{{ t('订阅选项加载失败。','Could not load subscription options.') }} {{ subError }}</Notice>
  <div v-if="data && global && draft" class="stack">
    <fieldset class="stack" :disabled="busy || saving || !!error">
      <section v-if="isGlobal" class="csp-panel stack">
        <h2>{{ t('继承与空组处理','Inheritance and fallback') }}</h2>
        <p>{{ t('影响预览和实时导出。关闭继承的组仍受停用和安全限制。','Applies to previews and live exports. Opting out never bypasses deactivation or safety restrictions.') }}</p>
        <label class="row"><input v-model="global.empty_fallback_pass" type="checkbox">{{ t('所有空组使用 PASS，继续匹配后续规则，而非直连。','Use PASS for all empty groups. Continue matching instead of connecting directly.') }}</label>
        <h2>{{ t('节点条件','Node conditions') }}</h2>
        <Conditions v-model="global.spec.conditions" :subscriptions="subs ?? []" />
      </section>
      <template v-else>
        <section class="csp-panel stack">
        <h2>{{ t('组设置','Group settings') }}</h2>
        <div class="grid">
          <label class="field">{{ t('组名','Group name') }}<input v-model="draft.name" required></label>
          <label class="field">{{ t('类型','Type') }}<select v-model="draft.group_type"><option v-for="kind in groupTypes" :key="kind" :value="kind">{{ typeName(kind) }}</option></select></label>
          <label class="field">{{ t('组顺序（从 0 开始）','Group position (zero-based)') }}<input v-model.number="draft.position" type="number" min="0" required></label>
          <template v-if="draft.group_type === 'urltest'">
            <label class="field">{{ t('间隔（秒，0 为停用）','Interval (s, 0 disables)') }}<input v-model.number="draft.urltest_interval" type="number" min="0" max="86400" placeholder="300"></label>
            <label class="field">{{ t('容差 (ms)','Tolerance (ms)') }}<input v-model.number="draft.urltest_tolerance" type="number" min="0" max="60000" placeholder="50"></label>
          </template>
        </div>
        <div class="csp-head inheritance">
          <h3>{{ t('节点条件','Node conditions') }}</h3>
          <label class="row"><input v-model="draft.inherit_global_filter" type="checkbox">{{ t('继承全局条件','Inherit global conditions') }} · {{ global.spec.conditions.length }}</label>
        </div>
        <p class="muted">{{ global.empty_fallback_pass ? t('全局空组处理：PASS，继续匹配后续规则。','Empty groups: global PASS continues matching.') : t('已关闭全局空组 PASS。','Global PASS for empty groups is off.') }}</p>
        <details v-if="draft.inherit_global_filter && global.spec.conditions.length">
          <summary>{{ t('查看继承的条件','Inspect inherited conditions') }}</summary>
          <Conditions readonly :model-value="global.spec.conditions" :subscriptions="subs ?? []" />
        </details>
        </section>
        <Sources v-model="draft.sources" :groups="data.all" :group-id="draft.id" :subscriptions="subs ?? []" :busy="saving" />
      </template>
      <div class="csp-head">
        <div v-if="!isGlobal" class="row">
          <select v-model="target" :aria-label="t('预览目标','Preview target')"><option value="">{{ t('仅解析成员','Resolve members') }}</option><option v-for="item in ['mihomo','singbox','surge','qx']" :key="item">{{ item }}</option></select>
          <button :disabled="previewing" @click="runPreview">{{ previewing ? t('解析中…','Resolving…') : t('预览草稿','Preview draft') }}</button>
        </div>
        <div class="row">
          <button class="primary" :disabled="!dirty && !isNew" @click="save">{{ saving ? t('保存中…','Saving…') : t('保存','Save') }}</button>
          <span class="muted" role="status">{{ dirty ? t('未保存','Unsaved') : success ? t('已保存','Saved') : '' }}</span>
        </div>
      </div>
    </fieldset>
    <Notice v-if="failure" tone="error">{{ failure }}</Notice>
    <section v-if="preview" class="csp-panel stack csp-changed">
      <div class="csp-head" role="status">
        <h2>{{ t('草稿解析结果','Draft resolution') }}</h2>
        <span class="muted">{{ target || t('仅解析成员','Resolve members') }}</span>
      </div>
      <dl class="counts">
        <div><dt>{{ t('候选节点','Candidates') }}</dt><dd>{{ preview.candidate_count }}</dd></div>
        <div><dt>{{ t('排除','Excluded') }}</dt><dd>{{ preview.excluded_count }}</dd></div>
        <div><dt>{{ t('直属成员','Direct members') }}</dt><dd class="members">{{ preview.member_count }}</dd></div>
        <div><dt>{{ t('展开节点','Expanded nodes') }}</dt><dd>{{ preview.node_count }}</dd></div>
      </dl>
      <Notice v-if="!preview.member_count" tone="warning">{{ t('无直属成员，导出前请核对空组处理和目标支持。','No direct members. Check empty group behavior and target support before export.') }}</Notice>
      <p v-if="target && target !== 'mihomo'" class="muted">{{ t('此目标仅输出兼容节点，不导出组或规则。下列成员来自解析预览，不代表客户端产物。','This target exports compatible nodes only, without groups or rules. Members below are resolver output, not the client artifact.') }}</p>
      <p v-for="(count,reason) in preview.exclusion_summary" :key="reason">{{ reason }} · {{ count }}</p>
      <Notice v-for="(issue,i) in preview.diagnostics" :key="i" :tone="issue.severity === 'error' ? 'error' : 'warning'">{{ issue.code === 'target_compilation_warning' ? t('目标编译未通过，请在导出页检查生成诊断。','Target compilation failed. Review generation diagnostics in Exports.') : issue.code }} {{ issue.reason }}</Notice>
      <ol :start="(page-1)*25+1"><li v-for="(member,i) in preview.members.slice((page-1)*25,page*25)" :key="i">{{ member.display_name }} · {{ member.kind }}</li></ol>
      <Pager v-if="preview.member_count > 25" v-model:page="page" :total="preview.member_count" :page-size="25" />
      <LongText :text="preview.selection_digest" :label="t('选择摘要','Selection digest')" />
      <LongText v-if="preview.content_digest" :text="preview.content_digest" :label="t('目标内容摘要','Target content digest')" />
    </section>
  </div>
</template>
<style scoped>
fieldset { border:0; padding:0; margin:0; min-width:0 }
.row select { width:auto; max-width:100% }
.inheritance { border-top:1px solid var(--line); padding-top:16px }
.counts { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,9rem),1fr)); gap:16px; margin:0; padding-block:12px; border-block:1px solid var(--line) }
dt { color:var(--muted); font-size:.875rem }
dd { margin:4px 0 0; font-size:1.5rem; font-weight:650; font-variant-numeric:tabular-nums }
.members { color:var(--accent) }
li { overflow-wrap:anywhere; padding:8px 0; border-block-end:1px solid var(--line) }
</style>
