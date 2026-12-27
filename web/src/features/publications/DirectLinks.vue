<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '@/api/client'
import { t } from '@/locale'
import { Notice } from '@/ui'
import { clientURL, copyClient, invalidResponse, targets } from './delivery'
import { useOperation } from './useOperation'

interface AuthStatus { export_mode: 'open'|'protected'; export_auth_enabled: boolean; token_configured: boolean }
const target = ref('mihomo')
const base = ref('')
const mode = ref<'open'|'protected'|'unconfigured'>()
const copied = ref(false)
function reset() { mode.value = undefined; base.value = ''; copied.value = false }
const { busy, run, error } = useOperation(reset)
const address = computed(() => mode.value && mode.value !== 'unconfigured' ? clientURL(base.value, `/${target.value}`) : '')

function load() {
  reset()
  void run(async signal => {
    const [auth, settings] = await Promise.all([
      api.get<AuthStatus>('/api/v1/settings/auth', {signal}),
      api.get<{public_base_url:string}>('/api/v1/settings/public-base-url', {signal}),
    ])
    signal.throwIfAborted()
    if (typeof auth?.token_configured !== 'boolean' || typeof auth.export_auth_enabled !== 'boolean' ||
        auth.export_mode !== (auth.export_auth_enabled ? 'protected' : 'open') || typeof settings?.public_base_url !== 'string') throw invalidResponse()
    base.value = clientURL(settings.public_base_url, '')
    mode.value = auth.export_auth_enabled && !auth.token_configured ? 'unconfigured' : auth.export_mode
  })
}
onMounted(load)
function copy() {
  if (!address.value || busy.value) return
  copied.value = false
  void run(async signal => {
    const accepted = await copyClient(base.value, `/${target.value}`)
    signal.throwIfAborted()
    copied.value = accepted
  })
}
</script>

<template>
  <section class="section stack">
    <div class="row">
      <h2>{{ t('通用实时直链','Direct live URL') }}</h2>
      <button type="button" class="ghost" :disabled="busy" @click="load">{{ t('刷新访问状态','Refresh access status') }}</button>
    </div>
    <p>{{ t('每次请求都使用最新保存的配置。这些地址由导出认证统一控制，无法单独撤销。','Each request uses the latest saved configuration. Export authentication applies to all direct URLs. They cannot be revoked individually.') }}</p>
    <Notice v-if="error" tone="error" @retry="load">{{ error }}</Notice>
    <Notice v-if="mode==='unconfigured'" tone="warning">
      {{ t('导出认证已开启，但没有系统令牌。直链将拒绝访问。请设置系统令牌，或使用可单独撤销的实时订阅。','Export authentication is on but no system token is set. Direct requests are denied. Configure a system token or use a revocable live subscription.') }}
      <a href="#/settings/auth">{{ t('访问安全','Access security') }}</a>
    </Notice>
    <p v-else-if="mode==='protected'">{{ t('受保护。只复制不含凭据的地址。请在可信客户端单独设置 Bearer 认证，不要分享系统令牌。','Protected. Only the address is copied. Configure Bearer authentication separately in a trusted client. Never share the system token.') }}</p>
    <Notice v-else-if="mode==='open'" tone="warning">{{ t('导出开放。知道地址的人无需令牌即可获取配置和节点凭据。','Exports are open. Anyone with the address can retrieve the configuration and node credentials without a token.') }}</Notice>
    <p v-else-if="busy" role="status">{{ t('正在读取访问设置…','Reading access settings…') }}</p>
    <div class="row direct">
      <label class="field">{{ t('客户端','Client') }}
        <select v-model="target" :disabled="busy" @change="copied=false">
          <option v-for="option in targets" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
      </label>
      <label class="field address">{{ t('无凭据地址','Address without credentials') }}
        <input type="text" readonly :value="address" spellcheck="false" @focus="($event.target as HTMLInputElement).select()" />
      </label>
      <button data-copy-direct type="button" :disabled="busy || !address" @click="copy">{{ t('复制地址','Copy address') }}</button>
    </div>
    <Notice v-if="copied" tone="success">{{ t('已复制地址，未附带令牌。','Address copied without a token.') }}</Notice>
  </section>
</template>

<style scoped>
.direct { align-items: end }
.address { flex: 1 1 18rem }
@media (max-width: 671px) { .direct > * { width: 100% } }
</style>
