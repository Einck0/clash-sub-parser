<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, api, errorText } from '@/api/client'
import { useDraft } from '@/draft'
import { t } from '@/locale'
import { PageHeader, Notice } from '@/ui'
import { connectionPatch, knownRevision, type Detail, type NodeRow } from './evidence'
import { path } from './inventory'

const props = defineProps<{node:NodeRow}>()
const router = useRouter()
const node = props.node
const destination = {name:'nodes-detail',params:{id:node.logical_id}}
const fields:Record<string,string[]> = {
  ss:['method','password'],vmess:['uuid','alter_id'],vless:['uuid'],trojan:['password'],hysteria2:['password'],
  wireguard:['private_key','public_key','pre_shared_key','local_address','reserved','mtu','dns'],
  tuic:['uuid','password','congestion_control','udp_relay_mode'],http:['username','password'],socks5:['username','password'],anytls:['password'],
}
const secrets = ['password','uuid','private_key','pre_shared_key','username']
const extra = node.protocol === 'wireguard' ? [] : ['sni','disable_sni','alpn','transport']
function formValues(value:NodeRow) {
  const credentials = value.credentials ?? {}
  const result:Record<string,string> = {display_name:value.display_name, server:value.server ?? '', port:String(value.port ?? '')}
  for (const key of [...(fields[value.protocol] ?? []), ...extra]) {
    const field = credentials[key] ?? (key === 'pre_shared_key' ? credentials.preshared_key : undefined)
    if (key === 'transport') result[key] = JSON.stringify(field ?? {},null,2)
    else if (key === 'reserved' && typeof field === 'string') result[key] = [...atob(field)].map(char => char.charCodeAt(0)).join(',')
    else result[key] = String(field ?? (key === 'disable_sni' ? false : ''))
  }
  return result
}
const before = reactive(formValues(node))
const expected = reactive({revision:node.connection_revision,name:node.display_name})
const latest = ref<NodeRow>()
const names = computed<Record<string,string>>(() => ({
  display_name:t('名称','Name'), server:t('服务器','Server'), port:t('端口','Port'), method:t('加密方法','Cipher'),
  password:t('密码','Password'), username:t('用户名','Username'), private_key:t('私钥','Private key'), public_key:t('公钥','Public key'),
  pre_shared_key:t('预共享密钥','Pre-shared key'),local_address:t('本地 CIDR（逗号分隔）','Local CIDRs (comma-separated)'),
  dns:t('DNS（逗号分隔）','DNS (comma-separated)'),reserved:t('保留字节（3 个，逗号分隔）','Reserved bytes (3, comma-separated)'),
  transport:t('传输参数（JSON 字符串映射）','Transport (JSON string map)'),disable_sni:t('禁用 SNI','Disable SNI'),
  congestion_control:t('拥塞控制','Congestion control'),udp_relay_mode:t('UDP 中继模式','UDP relay mode'),alpn:t('ALPN（逗号分隔）','ALPN (comma-separated)'),
}))
const groups = computed(() => [
  {title:t('连接地址','Endpoint'),keys:['display_name','server','port']},
  {title:t('协议与凭据','Protocol and credentials'),keys:fields[node.protocol] ?? []},
  {title:t('传输设置','Transport settings'),keys:extra},
].filter(group => group.keys.length))
const draft = reactive({...before})
const busy = ref(false)
const reveal = ref(false)
const error = ref('')
const status = ref<'editing'|'conflict'|'unknown'|'saved'>('editing')
const readback = ref<'idle'|'checking'|'complete'|'failed'>('idle')
const connectionChanged = ref(false)
const dirty = computed(() => status.value !== 'saved' && Object.keys(before).some(k => draft[k] !== before[k]))
useDraft(() => dirty.value || busy.value)
const url = `${path}/${encodeURIComponent(node.logical_id)}`
async function checkSaved() {
  readback.value = 'checking'
  try {
    const {node:current} = await api.get<Detail>(url)
    if (current.logical_id !== node.logical_id || !knownRevision(current)) throw Error('invalid_node_readback')
    connectionChanged.value ||= current.connection_revision !== expected.revision
    readback.value = 'complete'
  } catch { readback.value = 'failed' }
}
async function readLatest() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const {node:current} = await api.get<Detail>(url)
    if (current.logical_id !== node.logical_id || current.protocol !== node.protocol || !knownRevision(current)) throw Error('invalid_node_readback')
    latest.value = current
  } catch (cause) { error.value = errorText(cause) }
  finally { busy.value = false }
}
function acceptLatest() {
  const current = latest.value
  if (!current) return
  const edits = Object.fromEntries(Object.entries(draft).filter(([key,value]) => value !== before[key]))
  Object.assign(before,formValues(current))
  Object.assign(draft,before,edits)
  expected.revision = current.connection_revision
  expected.name = current.display_name
  latest.value = undefined
  status.value = 'editing'
}
async function save() {
  if (busy.value || !dirty.value || status.value !== 'editing' || !knownRevision(node)) return
  let patch:Record<string,unknown>
  try { patch = connectionPatch(before,draft) }
  catch { error.value = t('请检查端口、数字、保留字节与传输参数格式。','Check port, numbers, reserved bytes and transport format.'); return }
  if (!Object.keys(patch).length) {
    Object.assign(draft,before)
    error.value = ''
    return
  }
  if (patch.display_name === '' || patch.server === '') {
    error.value = t('名称和服务器不能为空。','Name and server cannot be empty.')
    return
  }
  busy.value = true
  error.value = ''
  try {
    const result = await api.patch<Detail>(`${url}/connection`, {
      ...patch, expected_connection_revision:expected.revision, expected_display_name:expected.name,
    })
    status.value = 'saved'
    reveal.value = false
    connectionChanged.value = !!result?.node && result.node.connection_revision !== expected.revision
    await checkSaved()
  } catch (cause) {
    if (cause instanceof ApiError && cause.status === 500 && cause.code === 'node_connection_committed_readback_failed') {
      status.value = 'saved'
      readback.value = 'failed'
      reveal.value = false
    } else if (cause instanceof ApiError && cause.status === 409) status.value = 'conflict'
    else if (!(cause instanceof ApiError) || cause.status === 0 || cause.status >= 500 || cause.code === 'invalid_response') status.value = 'unknown'
    else error.value = errorText(cause)
  } finally { busy.value = false }
}
</script>
<template>
  <form class="stack" autocomplete="off" @submit.prevent="save">
    <PageHeader :title="t('编辑连接','Edit connection')" :description="`${node.protocol} · ${node.display_name}`">
      <button type="button" :disabled="busy" @click="router.replace(destination)">{{ status==='saved' ? t('返回详情','Back to details') : t('取消','Cancel') }}</button>
      <button v-if="status==='editing'" class="primary" :disabled="!dirty || busy || !knownRevision(node)">{{ busy ? t('保存中','Saving') : t('保存连接','Save connection') }}</button>
    </PageHeader>
    <Notice v-if="error" tone="error">{{ error }}</Notice>
    <Notice v-if="!knownRevision(node)" tone="warning">{{ t('无法确认连接版本，不能安全保存。','Connection revision unavailable. Saving is disabled.') }}</Notice>
    <Notice v-if="status==='conflict'" tone="warning">{{ t('连接或名称已改变，草稿仍保留。先读取最新版本，再决定是否将草稿改动应用到它。','The connection or name changed. Your draft is intact. Read the latest version before applying your changes to it.') }} <button type="button" :disabled="busy" @click="readLatest">{{ t('读取最新版本','Read latest version') }}</button></Notice>
    <div v-if="latest && status==='conflict'" class="csp-panel stack">
      <p>{{ t('最新版本','Latest revision') }} {{ latest.connection_revision }} · {{ latest.display_name }} · {{ latest.server }}:{{ latest.port }}</p>
      <p class="muted">{{ t('仅保留你编辑过的字段；其他字段采用最新值。再次保存前请检查草稿。','Only your edited fields will be retained; other fields adopt their latest values. Review the draft before saving again.') }}</p>
      <button type="button" @click="acceptLatest">{{ t('保留改动并核对新草稿','Keep edits and review updated draft') }}</button>
    </div>
    <Notice v-if="status==='unknown'" tone="warning">{{ t('保存结果未知，未重试。草稿仍保留，请先核对节点详情。','Save outcome unknown. Nothing was retried. Your draft is intact; check node details first.') }} <RouterLink :to="destination" target="_blank" rel="noopener">{{ t('核对详情','Review details') }}</RouterLink></Notice>
    <Notice v-if="status==='saved'">{{ t('保存成功。','Saved.') }} {{ connectionChanged ? t('连接版本已更新，需要重新探测。','Connection revision changed. Probe again.') : '' }}</Notice>
    <p v-if="readback==='checking'" role="status">{{ t('正在读回最新连接…','Reading back the saved connection…') }}</p>
    <Notice v-if="readback==='failed'" tone="warning" @retry="checkSaved">{{ t('保存已完成，但读回失败。重试只会读取，不会再次保存。','Saved, but readback failed. Retry reads only; it does not save again.') }}</Notice>
    <div v-if="status!=='saved'" class="csp-panel stack editor">
    <div class="csp-head">
      <p class="muted">{{ t('仅提交改动的字段。连接变更后需重新探测。','Only changed fields are sent. Probe again after connection changes.') }}</p>
      <label class="row"><input v-model="reveal" type="checkbox">{{ t('显示凭据和传输参数','Reveal credentials and transport') }}</label>
    </div>
    <section v-for="(group,index) in groups" :key="index" class="stack">
      <h2>{{ group.title }}</h2>
      <label v-for="key in group.keys" :key="key" class="field" :class="{edited:before[key]!==draft[key]}">
        <span>{{ names[key] ?? key.toUpperCase() }}</span>
        <template v-if="key === 'transport'">
          <textarea v-if="reveal" v-model="draft[key]" :disabled="busy" rows="6" spellcheck="false" />
          <span v-else>{{ t('已隐藏','Hidden') }}</span>
        </template>
        <input v-else-if="key === 'disable_sni'" v-model="draft[key]" :disabled="busy" type="checkbox" true-value="true" false-value="false">
        <input v-else v-model="draft[key]" :type="secrets.includes(key) && !reveal ? 'password' : 'text'" :disabled="busy" :required="['display_name','server','port'].includes(key)" spellcheck="false" autocomplete="off">
      </label>
    </section>
    </div>
  </form>
</template>
<style scoped>
form { max-width:64rem; overflow-wrap:anywhere }
.editor { border-radius:16px }
.editor section { padding-top:16px; border-top:1px solid var(--line) }
.field { align-items:center; min-height:44px; grid-template-columns:minmax(0,1fr) minmax(0,2.4fr); gap:16px }
.edited > span:first-child { color:var(--accent); font-weight:650 }
textarea { font-family:var(--mono) }
@media(max-width:680px){.field { grid-template-columns:minmax(0,1fr); gap:4px }}
</style>
