<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorText } from '@/api/client'
import { useDraft } from '@/draft'
import { t } from '@/locale'
import { PageHeader, Notice } from '@/ui'
import { connectionPatch, type Detail, type NodeRow } from './evidence'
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
const credentials = node.credentials ?? {}
const before:Record<string,string> = {display_name:node.display_name, server:node.server ?? '', port:String(node.port ?? '')}
for (const key of [...(fields[node.protocol] ?? []), ...extra]) {
  const value = credentials[key] ?? (key === 'pre_shared_key' ? credentials.preshared_key : undefined)
  if (key === 'transport') before[key] = JSON.stringify(value ?? {},null,2)
  else if (key === 'reserved' && typeof value === 'string') before[key] = [...atob(value)].map(char => char.charCodeAt(0)).join(',')
  else before[key] = String(value ?? (key === 'disable_sni' ? false : ''))
}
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
const saved = ref(false)
const conflict = ref(false)
const dirty = computed(() => !saved.value && Object.keys(before).some(k => draft[k] !== before[k]))
useDraft(() => dirty.value)
async function save() {
  if (busy.value || !dirty.value) return
  let patch:Record<string,unknown>
  try { patch = connectionPatch(before,draft) }
  catch { error.value = t('请检查端口、数字、保留字节与传输参数格式。','Check port, numbers, reserved bytes and transport format.'); return }
  busy.value = true
  error.value = ''
  try {
    const url = `${path}/${encodeURIComponent(node.logical_id)}`
    const {node:current} = await api.get<Detail>(url)
    if (current.connection_revision !== node.connection_revision || current.updated_at !== node.updated_at) { conflict.value = true; return }
    await api.patch<Detail>(`${url}/connection`,patch)
    saved.value = true
    await router.replace(destination)
  } catch (cause) { error.value = errorText(cause) }
  finally { busy.value = false }
}
</script>
<template>
  <form class="stack" autocomplete="off" @submit.prevent="save">
    <PageHeader :title="t('编辑连接','Edit connection')" :description="`${node.protocol} · ${node.display_name}`">
      <button type="button" :disabled="busy" @click="router.replace(destination)">{{ t('取消','Cancel') }}</button>
      <button class="primary" :disabled="!dirty || busy || conflict">{{ busy ? t('保存中','Saving') : t('保存连接','Save connection') }}</button>
    </PageHeader>
    <Notice v-if="error" tone="error">{{ error }}</Notice>
    <Notice v-if="conflict" tone="warning">{{ t('节点已被修改。请保留所需改动，返回详情核对最新连接。','The node changed. Keep your edits and review the latest connection in details.') }}</Notice>
    <div class="csp-panel stack editor">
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
