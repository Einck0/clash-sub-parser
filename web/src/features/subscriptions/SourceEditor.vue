<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, ApiError } from '@/api/client'
import { session } from '@/features/auth/session'
import { t } from '@/locale'
import { useDraft, confirmDiscard } from '@/draft'
import { backToList } from '@/router'
import { Notice, PageHeader } from '@/ui'
import { useRead } from '../probes/reads'
import { root, path, checkReferences, readSource, explain, useLifetime, type Source } from './sources'

const props=defineProps<{id:string}>()
const creating=props.id==='new'
const router=useRouter(), life=useLifetime()
const {data,error,busy,refresh}=useRead(async signal=>creating?null:readSource(props.id,signal))
function fields(source?:Source|null) {
  const config=source?.config
  return {
    name:source?.name??'',prefix:source?.prefix??'',enabled:source?.enabled??true,
    refresh_policy:{interval_seconds:86400,timeout_seconds:30,max_response_bytes:10485760,fetch_route:'inherit',user_agent_policy:'',...source?.refresh_policy},
    config:{cron_schedule:config?.cron_schedule??'',probe_policy:{mode:config?.probe_policy?.mode??'inherit',interval_seconds:config?.probe_policy?.interval_seconds??3600},
      rename_rules:(config?.rename_rules??[]).map(rule=>({...rule})),filter_rules:(config?.filter_rules??[]).map(rule=>({...rule}))},
  }
}
const base=ref(fields()), draft=ref(fields()), revision=ref(''), address=ref(''), saving=ref(false), fault=ref(''), conflict=ref(false)
const manual=computed(()=>data.value?.source_kind==='manual')
const dirty=computed(()=>!!address.value||JSON.stringify(base.value)!==JSON.stringify(draft.value))
useDraft(()=>dirty.value)
watch(()=>session.generation,()=>{address.value='';saving.value=false})
function load() {
  base.value=fields(data.value);draft.value=fields(data.value);revision.value=data.value?.revision??''
  address.value='';fault.value='';conflict.value=false
}
watch(data,()=>{ if (!conflict.value) load() })
function difference<T extends object>(before:T,after:T):Partial<T> {
  const changed:Partial<T>={}
  for (const key of Object.keys(after) as (keyof T)[]) {
    if (creating||JSON.stringify(before[key])!==JSON.stringify(after[key])) changed[key]=after[key]
  }
  return changed
}
function rebase() {
  const latest=fields(data.value), before=base.value, after=draft.value
  draft.value={...latest,...difference(before,after),
    refresh_policy:{...latest.refresh_policy,...difference(before.refresh_policy,after.refresh_policy)},
    config:{...latest.config,...difference(before.config,after.config)}}
  base.value=latest;revision.value=data.value!.revision;conflict.value=false;fault.value=''
}
function discard() { if (!dirty.value||confirmDiscard()) load() }
// Keep the focused control with its rule, even for two identical patterns.
const ruleKeys = new WeakMap<object, number>()
let nextRule = 0
function ruleKey(rule: object) {
  if (!ruleKeys.has(rule)) ruleKeys.set(rule, ++nextRule)
  return ruleKeys.get(rule)!
}
function swap<T>(list:T[],index:number) {list.splice(index-1,2,list[index],list[index-1])}
async function save() {
  if (saving.value||conflict.value||(!creating&&!revision.value)) return
  const before=base.value, after=draft.value
  const {refresh_policy,config,...body}=difference(before,after)
  const patch=difference(before.config,after.config)
  if (manual.value) delete patch.cron_schedule
  const policy=difference(before.refresh_policy,after.refresh_policy)
  const payload={...body,
    ...(address.value.trim()?{source_url_secret_ref:address.value.trim()}:{}),
    ...(!manual.value&&Object.keys(policy).length?{refresh_policy:policy}:{}),
    ...(Object.keys(patch).length?{config:{...patch,probe_policy:patch.probe_policy?.mode==='custom'?patch.probe_policy:patch.probe_policy?{mode:patch.probe_policy.mode}:undefined}}:{}),
  }
  const generation=session.generation
  saving.value=true;fault.value=''
  try {
    if (!creating&&before.enabled&&!after.enabled) {
      await checkReferences(props.id,life.signal)
      if (!life.current(generation)) return
    }
    const result=creating?await api.post<Source>(root,payload,{signal:life.signal}):await api.patch<Source>(path(props.id),payload,{signal:life.signal,headers:{'If-Match':revision.value}})
    if (!life.current(generation)) return
    address.value='';base.value=fields(result);draft.value=fields(result)
    await router.replace({name:'subscriptions-detail',params:{id:result.id}})
  } catch(e) {
    if (!life.current(generation)) return
    fault.value=explain(e)
    if (!creating&&e instanceof ApiError && e.code==='revision_conflict') {conflict.value=true;await refresh()}
    if (creating&&(!(e instanceof ApiError)||e.status===0||e.status>=500)) fault.value+=t(' 请先重读列表确认是否已创建。',' Check the list before retrying creation.')
  } finally {if (life.current(generation)) saving.value=false}
}
</script>
<template>
  <PageHeader :title="creating?t('新增远程订阅','New remote subscription'):t('编辑订阅','Edit subscription')">
    <button @click="backToList">{{ t('返回列表','Back to list') }}</button>
  </PageHeader>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
  <p v-if="busy" role="status">{{ t('读取配置中…','Loading configuration…') }}</p>
  <form v-if="creating||revision" class="csp-panel editor" autocomplete="off" :aria-busy="saving" @submit.prevent="save">
    <fieldset class="stack" :disabled="saving">
      <div class="csp-head">
        <h2>{{ t('来源信息','Source information') }}</h2>
        <label><input type="checkbox" v-model="draft.enabled">{{ t('启用订阅','Enable subscription') }}</label>
      </div>
      <div class="grid">
        <label class="field">{{ t('订阅名称','Subscription name') }}<input v-model="draft.name" required></label>
        <label class="field">{{ t('节点前缀','Node prefix') }}<input v-model="draft.prefix"></label>
      </div>
      <template v-if="!manual">
        <label class="field">{{ creating?t('订阅地址','Subscription URL'):t('替换地址','Replacement URL') }}
          <input type="password" autocomplete="new-password" v-model="address" :required="creating" pattern="https?://.+" :placeholder="creating?'https://…':t('留空保留原地址','Leave blank to keep the current URL')">
        </label>
        <Notice v-if="!creating && address" tone="warning">{{ t('更换地址使旧原文下载失效，已采用的节点保留至下次成功抓取。','Changing the URL invalidates the original download. Adopted nodes remain until the next successful fetch.') }}</Notice>
        <section class="section stack">
          <div class="csp-head">
            <h2>{{ t('定时与抓取','Schedule and fetching') }}</h2>
            <RouterLink to="/subscriptions/fetch-settings">{{ t('系统抓取设置','System fetch settings') }}</RouterLink>
          </div>
          <div class="grid">
            <label class="field">{{ t('抓取间隔（秒）','Interval (s)') }}<input v-model.number="draft.refresh_policy.interval_seconds" type="number" min="1" required></label>
            <label class="field">{{ t('定时表达式（优先于间隔）','Cron (overrides interval)') }}<input v-model="draft.config.cron_schedule" placeholder="0 8 * * *"></label>
            <label class="field">{{ t('超时（秒）','Timeout (s)') }}<input v-model.number="draft.refresh_policy.timeout_seconds" type="number" min="1" required></label>
            <label class="field">{{ t('响应上限（字节）','Response limit (bytes)') }}<input v-model.number="draft.refresh_policy.max_response_bytes" type="number" min="1" required></label>
            <label class="field">{{ t('抓取路径','Fetch route') }}<select v-model="draft.refresh_policy.fetch_route"><option value="inherit">{{ t('跟随系统','Inherit') }}</option><option value="direct">{{ t('直连','Direct') }}</option><option value="proxy">{{ t('强制系统代理','Require system proxy') }}</option></select></label>
            <label class="field">User-Agent<input v-model="draft.refresh_policy.user_agent_policy" maxlength="256" :placeholder="t('留空跟随系统','Leave blank to inherit')"></label>
          </div>
          <p class="muted">{{ t('定时采用服务器时区的五段表达式。强制代理不可用时抓取会失败，不会直连。','Cron uses five fields in server time. A required proxy never falls back to a direct connection.') }}</p>
        </section>
        <section class="section stack">
          <h2>{{ t('节点处理','Process incoming nodes') }}</h2>
          <p class="muted">{{ t('下次抓取按顺序重命名，再按原名和新名过滤。排除优先。','On the next fetch, apply renames in order. Match filters against original and renamed names; exclusions win.') }}</p>
          <div class="csp-head">
            <h3>{{ t('重命名','Rename') }}</h3>
            <button type="button" @click="draft.config.rename_rules.push({pattern:'',replace:''})">{{ t('添加重命名规则','Add rename') }}</button>
          </div>
          <TransitionGroup name="rule">
            <div v-for="(rule,i) in draft.config.rename_rules" :key="ruleKey(rule)" class="row rule">
              <span class="muted">{{ i + 1 }}</span>
              <input v-model="rule.pattern" required :aria-label="t('匹配表达式','Match pattern')" :placeholder="t('匹配表达式','Match pattern')">
              <input v-model="rule.replace" :aria-label="t('替换为','Replace with')" :placeholder="t('替换为','Replace with')">
              <button type="button" :disabled="!i" @click="swap(draft.config.rename_rules,i)">{{ t('上移','Move up') }}</button>
              <button type="button" @click="draft.config.rename_rules.splice(i,1)">{{ t('移除','Remove') }}</button>
            </div>
          </TransitionGroup>
          <div class="csp-head">
            <h3>{{ t('过滤','Filter') }}</h3>
            <button type="button" @click="draft.config.filter_rules.push({type:'include',pattern:''})">{{ t('添加过滤规则','Add filter') }}</button>
          </div>
          <TransitionGroup name="rule">
            <div v-for="(rule,i) in draft.config.filter_rules" :key="ruleKey(rule)" class="row rule">
              <select v-model="rule.type" :aria-label="t('筛选方式','Filter operation')"><option value="include">{{ t('包含','Include') }}</option><option value="exclude">{{ t('排除','Exclude') }}</option></select>
              <input v-model="rule.pattern" required :aria-label="t('过滤表达式','Filter pattern')" :placeholder="t('过滤表达式','Filter pattern')">
              <button type="button" @click="draft.config.filter_rules.splice(i,1)">{{ t('移除','Remove') }}</button>
            </div>
          </TransitionGroup>
        </section>
      </template>
      <div class="section grid">
        <label class="field">{{ t('周期探测','Periodic probes') }}<select v-model="draft.config.probe_policy.mode"><option value="inherit">{{ t('跟随系统','Inherit') }}</option><option value="disabled">{{ t('关闭','Disabled') }}</option><option value="custom">{{ t('自定义','Custom') }}</option></select></label>
        <label v-if="draft.config.probe_policy.mode==='custom'" class="field">{{ t('探测间隔（秒）','Probe interval (s)') }}<input v-model.number="draft.config.probe_policy.interval_seconds" required type="number" min="60" max="604800"></label>
      </div>
      <Notice v-if="fault" tone="error">{{ fault }}</Notice>
      <section v-if="conflict && data && !error && !busy" class="stack">
        <h2>{{ t('服务器新版','Current server version') }}</h2>
        <p>{{ data.name }} · {{ data.enabled?t('已启用','Enabled'):t('已停用','Disabled') }} · {{ data.revision }}</p>
        <details><summary>{{ t('查看当前配置','Inspect saved configuration') }}</summary><pre>{{ JSON.stringify(fields(data),null,2) }}</pre></details>
        <div class="row"><button type="button" @click="rebase">{{ t('在新版应用我的改动','Apply my edits to this version') }}</button><button type="button" @click="discard">{{ t('放弃草稿并重载','Discard draft and reload') }}</button></div>
      </section>
      <div class="csp-head save">
        <button class="primary" :disabled="conflict||busy||!!error||!dirty||!draft.name.trim()">{{ saving ? t('保存中…','Saving…') : t('保存','Save') }}</button>
        <span v-if="dirty && !saving" class="muted">{{ t('有未保存的更改','Unsaved changes') }}</span>
        <RouterLink v-if="!creating" :to="{name:'chains',query:{target_id:id,target_type:'subscription'}}">{{ t('查看代理链引用','Check chain references') }}</RouterLink>
      </div>
    </fieldset>
  </form>
</template>
<style scoped>
.editor { border-radius: 16px; }
fieldset { padding: 0; border: 0; }
.editor .grid { grid-template-columns: repeat(auto-fit, minmax(min(100%, 280px), 1fr)); }
.editor .section { margin-top: 8px; padding-bottom: 0; }
.editor .muted { font-size: .875rem; }
.rule input { flex: 1 1 12rem; }
.rule select { flex: 0 1 10rem; }
.rule-move { transition: transform var(--motion-enter) var(--ease-out); }
.save { padding-top: 20px; margin-top: 12px; border-top: 1px solid var(--line); }
.save span { margin-inline-end: auto; }
</style>
