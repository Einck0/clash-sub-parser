<script setup lang="ts">
import { computed, onMounted, onScopeDispose, reactive, ref, shallowRef, watch } from 'vue'
import { api, ApiError, errorText } from '@/api/client'
import { useDraft, confirmDiscard } from '@/draft'
import { refreshSession, session } from '@/features/auth/session'
import { t } from '@/locale'
import { Notice, Overlay } from '@/ui'

const props = defineProps<{section:'auth'|'public-base-url'|'subscription-fetch'|'probe-timeout'}>()
const path = `/api/v1/settings/${props.section}`
const form = reactive({probe_timeout_seconds: 0, public_base_url: '', mode: '', user_agent: '', admin_auth_enabled: false, export_auth_enabled: false})
const server = ref<Record<string, unknown>>({})
type Operation = { kind: 'read'|'save'; generation: number; controller: AbortController }
const active = shallowRef<Operation>()
const busy = computed(() => !!active.value)
const baseline = ref(''), error = ref(''), success = ref(false)
const pendingRead = ref<''|'unknown'|'accepted'>('')
const interruptedRead = ref(false)
const confirm = ref(false), secret = ref(''), repeated = ref(''), secretMode = ref<'keep'|'replace'|'clear'>('keep')
const dirty = computed(() => !!baseline.value && (baseline.value !== JSON.stringify(form) || secretMode.value !== 'keep'))
useDraft(() => dirty.value || busy.value && !!baseline.value)
function resetSecret() { secret.value = ''; repeated.value = ''; secretMode.value = 'keep' }
watch(secretMode, () => { secret.value = ''; repeated.value = '' }, {flush:'sync'})
function owns(op:Operation) {
  return active.value === op && op.generation === session.generation
}
function cancel() {
  const op = active.value
  active.value = undefined
  op?.controller.abort()
  resetSecret()
  confirm.value = false
}
watch(() => session.generation, () => {
  // A token change can lock this very session during refreshSession. Keep the
  // acknowledged write distinct from a PUT whose response never reached us.
  if (active.value?.kind === 'save' && !pendingRead.value) pendingRead.value = 'unknown'
  if (active.value?.kind === 'read' && !pendingRead.value) interruptedRead.value = true
  cancel()
  success.value = false
  error.value = ''
  if (!baseline.value) interruptedRead.value = true
}, {flush:'sync'})
onScopeDispose(cancel)
const origin = window.location.origin
function validURL(value: string, proxy: boolean) {
  try {
    const url = new URL(value)
    if (!/^https?:\/\//i.test(value) || /[?#\\\s]/.test(value)) return false
    if (!proxy) return !url.username && !url.password
    return url.pathname==='/' && /:[1-9]\d{0,4}\/?$/.test(value)
  } catch { return false }
}
const validation = computed(() => {
  if (props.section==='probe-timeout' && (!Number.isInteger(form.probe_timeout_seconds) || form.probe_timeout_seconds<1 || form.probe_timeout_seconds>30)) return t('请输入 1 到 30 的整数。','Enter an integer from 1 to 30.')
  if (props.section==='public-base-url' && form.public_base_url.trim() && !validURL(form.public_base_url.trim(), false)) return t('使用 HTTP(S) 地址，不含凭据、查询或片段。','Use an HTTP(S) address without credentials, query or fragment.')
  if (props.section==='subscription-fetch') {
    if (form.mode==='proxy' && (secretMode.value==='clear' || secretMode.value==='keep' && !server.value.configured_proxy_endpoint)) return t('代理模式需要代理地址。','Proxy mode requires an endpoint.')
    if (secretMode.value==='replace' && !validURL(secret.value.trim(),true)) return t('请输入带明确端口的 HTTP(S) 代理地址，不含路径、查询或片段。','Use an HTTP(S) proxy with explicit port and no path, query or fragment.')
    if (/\/\/|^(basic|bearer) /i.test(form.user_agent.trim()) || form.user_agent.length>256) return t('User-Agent 最多 256 字符，不含 URL 或凭据。','Use up to 256 characters without URLs or credentials.')
  }
  if (props.section==='auth' && secretMode.value==='replace' && (!secret.value.trim() || secret.value !== repeated.value || secret.value !== secret.value.trim())) return t('请两次输入相同的非空令牌，首尾不留空格。','Enter the same non-empty token twice, without surrounding spaces.')
  return ''
})
const missingToken = computed(() => secretMode.value==='clear' || secretMode.value==='keep' && !server.value.token_configured)
const openAdmin = computed(() => !form.admin_auth_enabled || missingToken.value)
function payload() {
  switch(props.section) {
    case 'probe-timeout': return {probe_timeout_seconds:form.probe_timeout_seconds}
    case 'public-base-url': return {public_base_url:form.public_base_url.trim()}
    case 'auth': return {
      admin_auth_enabled:form.admin_auth_enabled, export_auth_enabled:form.export_auth_enabled,
      ...(secretMode.value==='clear' ? {clear_token:true} : secretMode.value==='replace' ? {token:secret.value.trim()} : {}),
    }
    case 'subscription-fetch': return {
      mode:form.mode, user_agent:form.user_agent.trim(),
      ...(secretMode.value==='clear' ? {clear_proxy_url:true} : secretMode.value==='replace' ? {proxy_url:secret.value.trim()} : {}),
    }
  }
}
function accept(value:Record<string,unknown>) {
  const invalid = new ApiError(200,'invalid_response','Invalid settings')
  if (!value || typeof value !== 'object') throw invalid
  switch(props.section) {
    case 'probe-timeout': {
      const seconds = value.probe_timeout_seconds
      if (typeof seconds!=='number' || !Number.isInteger(seconds) || seconds<1 || seconds>30) throw invalid
      form.probe_timeout_seconds = seconds
      break
    }
    case 'public-base-url':
      if (typeof value.public_base_url!=='string' || value.public_base_url && !validURL(value.public_base_url,false)) throw invalid
      form.public_base_url = value.public_base_url
      break
    case 'auth':
      if (typeof value.admin_auth_enabled!=='boolean' || typeof value.export_auth_enabled!=='boolean' || typeof value.token_configured!=='boolean' ||
        !['open','protected'].includes(String(value.admin_mode)) || !['open','protected'].includes(String(value.export_mode))) throw invalid
      form.admin_auth_enabled = value.admin_auth_enabled
      form.export_auth_enabled = value.export_auth_enabled
      break
    case 'subscription-fetch':
      if (typeof value.mode!=='string' || !['environment','direct','proxy'].includes(value.mode) || typeof value.user_agent!=='string' ||
          typeof value.configured_proxy_endpoint!=='string' || typeof value.effective_proxy_endpoint!=='string' ||
          typeof value.credentials_present!=='boolean' || typeof value.effective_credentials_present!=='boolean' ||
          !['direct','proxy'].includes(String(value.effective_mode))) throw invalid
      form.mode = value.mode; form.user_agent = value.user_agent
      break
  }
  server.value = value
  resetSecret()
  baseline.value = JSON.stringify(form)
  pendingRead.value = ''
}
function reload() {
  if (busy.value || dirty.value && pendingRead.value !== 'accepted' && !confirmDiscard()) return
  return run('read')
}
onMounted(reload)
function requestSave() {
  if (!dirty.value || busy.value || validation.value || pendingRead.value) return
  if (props.section==='auth' || secretMode.value!=='keep' || props.section==='public-base-url') confirm.value = true
  else void save()
}
function save() {
  if (!dirty.value || busy.value || validation.value || pendingRead.value) return
  confirm.value = false
  return run('save')
}
async function run(kind:Operation['kind']) {
  const op = { kind, generation:session.generation, controller:new AbortController() }
  const { signal } = op.controller
  active.value = op
  error.value = ''; success.value = false; interruptedRead.value = false
  try {
    if (kind === 'save') {
      await api.put(path,payload(),{signal})
      if (!owns(op)) return
      pendingRead.value = 'accepted'
      resetSecret()
      if (props.section === 'auth') {
        await refreshSession()
        if (!owns(op)) return
        if (!session.authenticated) {
          error.value = t('请重新登录，再读取最新设置。','Sign in again, then reload the saved settings.')
          return
        }
      }
    }
    const value = await api.get<Record<string,unknown>>(path,{signal})
    if (!owns(op)) return
    accept(value)
    success.value = kind === 'save'
  } catch (cause) {
    if (!owns(op)) return
    const rejected = cause instanceof ApiError && cause.status >= 400 && cause.status < 500 && cause.status !== 408
    if (kind === 'save' && !pendingRead.value && !rejected) {
      pendingRead.value = 'unknown'
      resetSecret()
    }
    error.value = errorText(cause)
  } finally {
    if (owns(op)) active.value = undefined
  }
}
function authMode(mode:unknown) { return mode === 'protected' ? t('受保护','Protected') : t('开放','Open') }
function proxyDescription(endpoint:unknown, credentials:unknown) {
  if (!endpoint || typeof endpoint!=='string') return t('无代理','No proxy')
  if (!validURL(endpoint,false)) return t('端点不可显示','Endpoint hidden')
  return `${endpoint} · ${credentials ? t('已配置凭据','Credentials present') : t('无凭据','No credentials')}`
}
</script>

<template>
  <div class="stack editor">
    <Notice v-if="pendingRead && !busy" tone="warning" @retry="reload">
      {{ pendingRead === 'accepted'
        ? t('已写入，但未确认最新状态。请重读，不要再次提交。','Write accepted but not verified. Retry reading, not saving.')
        : t('写入结果未知。请重新读取并核对设置，不要再次提交。','Write outcome unknown. Reload and check the settings before saving again.') }}
      {{ error }}
    </Notice>
    <Notice v-else-if="interruptedRead" tone="warning" @retry="reload">{{ t('会话已变更，请重新读取设置。','Session changed. Reload settings.') }}</Notice>
    <Notice v-else-if="error" tone="error">{{ error }} <button v-if="!baseline" @click="reload">{{ t('重试','Retry') }}</button></Notice>
    <Notice v-if="success && !dirty" tone="success">{{ t('已保存并重新读取。','Saved and read back.') }}</Notice>
    <p v-if="busy" role="status">{{ active?.kind==='save' ? t('正在保存并核对设置…','Saving and checking settings…') : t('正在读取设置…','Reading settings…') }}</p>
    <form v-if="baseline" class="csp-panel" @submit.prevent="requestSave">
      <fieldset class="stack" :disabled="busy || !!pendingRead">
        <template v-if="section==='auth'">
          <h2>{{ t('认证范围','Authentication scope') }}</h2>
          <div class="setting">
            <div class="field">
              <strong>{{ t('管理控制台','Console access') }}</strong>
              <span class="muted">{{ t('当前','Current') }} · {{ authMode(server.admin_mode) }}</span>
            </div>
            <div class="field">
              <label><input v-model="form.admin_auth_enabled" type="checkbox">{{ t('启用管理认证','Require console authentication') }}</label>
              <p class="muted">{{ t('需要配置系统令牌才能保护控制台和管理接口。','Set a system token to protect the console and management API.') }}</p>
            </div>
          </div>
          <div class="setting">
            <div class="field">
              <strong>{{ t('通用直链','Direct URLs') }}</strong>
              <span class="muted">{{ t('当前','Current') }} · {{ authMode(server.export_mode) }}</span>
            </div>
            <div class="field">
              <label><input v-model="form.export_auth_enabled" type="checkbox">{{ t('启用导出认证','Require export authentication') }}</label>
              <p class="muted">{{ t('只控制通用直链，独立于管理认证。实时链接始终需要各自的专属凭据。','Controls direct URLs independently of console access. Live links always require their own credentials.') }}</p>
              <Notice v-if="form.export_auth_enabled && missingToken" tone="warning">{{ t('未配置系统令牌时，受保护的直链会拒绝所有请求。','Protected direct URLs deny all requests without a system token.') }}</Notice>
            </div>
          </div>
        </template>
        <template v-if="section==='public-base-url'">
          <h2>{{ t('客户端链接','Client links') }}</h2>
          <div class="setting">
            <label for="public-url">{{ t('公共 HTTP(S) 地址','Public HTTP(S) URL') }}</label>
            <div class="field">
              <input id="public-url" v-model="form.public_base_url" type="url" autocomplete="off" spellcheck="false" placeholder="https://example.org/csp" aria-describedby="url-note" />
              <p id="url-note" class="muted">{{ t('留空时使用浏览器当前地址。请确认服务器可信，以免把专属链接发给错误主机。','Leave blank to use the current origin. Choose a trusted server so dedicated links point to the right host.') }}</p>
              <div class="row">
                <button type="button" @click="form.public_base_url=origin">{{ t('使用当前地址','Use current origin') }}</button>
                <button type="button" class="ghost" @click="form.public_base_url=''">{{ t('清空','Clear') }}</button>
              </div>
            </div>
          </div>
        </template>
        <template v-if="section==='subscription-fetch'">
          <h2>{{ t('出站请求','Outbound requests') }}</h2>
          <div class="setting">
            <label for="fetch-mode">{{ t('抓取方式','Fetch mode') }}</label>
            <div class="field">
              <select id="fetch-mode" v-model="form.mode">
                <option value="environment">{{ t('继承环境变量','Environment') }}</option>
                <option value="direct">{{ t('直连','Direct') }}</option>
                <option value="proxy">{{ t('指定代理','Configured proxy') }}</option>
              </select>
              <p class="muted">{{ t('当前生效','Effective') }} · {{ server.effective_mode==='proxy' ? t('代理','Proxy') : t('直连','Direct') }} · {{ proxyDescription(server.effective_proxy_endpoint, server.effective_credentials_present) }}</p>
            </div>
          </div>
          <div class="setting">
            <label for="user-agent">User-Agent</label>
            <div class="field">
              <input id="user-agent" v-model="form.user_agent" maxlength="256" autocomplete="off" aria-describedby="agent-note" />
              <p id="agent-note" class="muted">{{ t('留空恢复默认客户端标识。','Leave blank to restore the default client identifier.') }}</p>
            </div>
          </div>
        </template>
        <template v-if="section==='auth' || section==='subscription-fetch'">
          <div class="setting">
            <div class="field">
              <label for="secret-mode">{{ section==='auth' ? t('系统令牌','System token') : t('保存的代理地址','Stored proxy URL') }}</label>
              <span v-if="section==='auth'" class="muted">{{ server.token_configured ? t('已配置','Configured') : t('未设置，控制台当前开放','Not set. The console is open.') }}</span>
              <span v-else class="muted">{{ proxyDescription(server.configured_proxy_endpoint, server.credentials_present) }}</span>
            </div>
            <div class="stack">
              <select id="secret-mode" v-model="secretMode">
                <option value="keep">{{ t('保留','Keep') }}</option>
                <option value="replace">{{ t('设置或替换','Set or replace') }}</option>
                <option value="clear">{{ t('清除','Clear') }}</option>
              </select>
              <template v-if="secretMode==='replace'">
                <label class="field">{{ section==='auth'?t('新令牌','New token'):t('带端口的 HTTP(S) 代理地址','HTTP(S) proxy with port') }}<input v-model="secret" type="password" autocomplete="new-password" /></label>
                <label v-if="section==='auth'" class="field">{{ t('再次输入令牌','Repeat token') }}<input v-model="repeated" type="password" autocomplete="new-password" /></label>
              </template>
            </div>
          </div>
        </template>
        <template v-if="section==='probe-timeout'">
          <h2>{{ t('单节点探测','Per-node probe') }}</h2>
          <div class="setting">
            <label for="timeout">{{ t('探测超时（秒）','Probe timeout (seconds)') }}</label>
            <div class="field">
              <input id="timeout" v-model.number="form.probe_timeout_seconds" type="number" min="1" max="30" step="1" required aria-describedby="timeout-note" />
              <p id="timeout-note" class="muted">{{ t('可设为 1–30 秒。当前已保存','Range: 1–30 seconds. Currently saved') }} · {{ server.probe_timeout_seconds }} s</p>
            </div>
          </div>
        </template>
        <Notice v-if="validation" tone="warning">{{ validation }}</Notice>
        <div class="row form-actions">
          <button type="submit" class="primary" :disabled="!dirty || !!validation || !!pendingRead">{{ t('保存此分区','Save section') }}</button>
          <button type="button" @click="reload">{{ t('重新读取','Reload') }}</button>
          <span v-if="dirty && !pendingRead" class="muted">{{ t('未保存','Unsaved') }}</span>
        </div>
      </fieldset>
    </form>
  </div>
  <Overlay :open="confirm" kind="dialog" :title="t('确认更改设置？','Confirm settings change?')" @close="confirm=false">
    <div class="stack">
      <template v-if="section==='auth'">
        <Notice v-if="openAdmin" tone="warning">{{ t('控制台将开放，任何可访问服务的人都能管理设置和订阅。','The console will be open. Anyone who can reach the service can manage settings and subscriptions.') }}</Notice>
        <Notice v-if="missingToken && form.export_auth_enabled" tone="warning">{{ t('未配置系统令牌，通用直链将拒绝访问。','No system token will be configured. Direct URLs will deny access.') }}</Notice>
        <Notice v-if="!form.export_auth_enabled" tone="warning">{{ t('关闭导出认证后，知道通用直链的人无需令牌即可读取配置和节点凭据。','Without export authentication, anyone with a direct URL can access the configuration and node credentials without a token.') }}</Notice>
        <p>{{ t('修改或清除令牌会注销所有管理会话，使用旧系统令牌的客户端需要更新。保存后将重新检查登录状态。','Replacing or clearing the token signs out all console sessions. Clients using the old system token need updating. Session status will be checked after saving.') }}</p>
      </template>
      <p v-else-if="section==='public-base-url'">{{ t('以后复制的客户端链接将使用新的地址。现有客户端不会自动更新。','Future client links use the new base URL. Existing clients are not updated automatically.') }}</p>
      <p v-else>{{ t('替换或清除已保存代理会影响后续使用它的订阅抓取，旧凭据将不可恢复。','Replacing or removing the stored proxy affects subsequent fetches that use it. Old credentials cannot be recovered.') }}</p>
    </div>
    <template #footer><button @click="confirm=false">{{ t('取消','Cancel') }}</button><button class="danger" @click="save">{{ t('确认保存','Confirm save') }}</button></template>
  </Overlay>
</template>

<style scoped>
.editor { max-width:58rem; overflow-wrap:anywhere }
form { border-radius:16px }
fieldset { padding:0; border:0; font-size:.875rem }
.setting { display:grid; grid-template-columns:minmax(0,1fr) minmax(0,2fr); gap:24px; padding-block:16px 4px; border-top:1px solid var(--line) }
.setting > label, .setting > .field:first-child > :first-child { font-size:1rem; font-weight:600 }
.setting > label { padding-top:10px }
.setting .stack { gap:12px }
.form-actions { border-top:1px solid var(--line); padding-top:16px }
input[type=number] { max-width:14rem }
@media(max-width:719px) {
  .setting { grid-template-columns:minmax(0,1fr); gap:8px }
  .setting > label { padding-top:0 }
}
</style>
