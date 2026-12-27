<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '@/api/client'
import { useDraft } from '@/draft'
import { t } from '@/locale'
import { PageHeader, LongText, Notice, Overlay } from '@/ui'
import { activate, copyClient, invalidResponse, prepare, readPublication, revoke, stateName, targetName, targets, type Preview, type Publication } from './delivery'
import Findings from './Findings.vue'
import { useOperation } from './useOperation'

const props = defineProps<{id: string}>()
const target = ref('mihomo'), prune = ref(false)
const current = computed(() => targets.find(x => x.value === target.value)!)
const draft = ref<Preview>()
const detail = ref<Publication>()
const pending = ref('')
const action = ref<'activate'|'revoke'>()
const message = ref('')
let token = ''
const canCopy = ref(false)
function forget() { token = ''; canCopy.value = false }
function reset() { draft.value = undefined; action.value = undefined; message.value = ''; forget() }
const { run, error, busy, findings } = useOperation(reset)
useDraft(() => !!draft.value || canCopy.value || busy.value)
const counts = computed(() => draft.value?.filter_counts)
const receipt = computed(() => draft.value ?? detail.value)
function generate() {
  if (busy.value) return
  reset()
  void run(async signal => {
    const result = await prepare(target.value, prune.value, signal)
    signal.throwIfAborted()
    draft.value = result
  })
}
function download() {
  if (!draft.value) return
  const blob = new Blob([draft.value.content], {type: 'application/octet-stream'})
  const file = document.createElement('a')
  file.href = URL.createObjectURL(blob)
  file.download = /^[\w.-]+\.(yaml|json|conf|txt)$/i.test(draft.value.filename) ? draft.value.filename : `${target.value}.txt`
  try { file.click() } finally { URL.revokeObjectURL(file.href) }
}
async function verify(id: string, signal: AbortSignal) {
  pending.value = id
  const fresh = await readPublication(id, signal)
  signal.throwIfAborted()
  if (detail.value && (fresh.target !== detail.value.target || fresh.content_digest !== detail.value.content_digest || fresh.snapshot_digest !== detail.value.snapshot_digest)) {
    forget()
    throw invalidResponse()
  }
  detail.value = fresh
  if (fresh.state !== 'active') forget()
  pending.value = ''
}
function reread() {
  const id = pending.value || detail.value?.id || props.id
  void run(signal => verify(id,signal))
}
onMounted(() => { if (props.id !== 'new') reread() })
function confirmAction() {
  const intent = action.value
  action.value = undefined
  void run(async signal => {
    if (intent === 'activate' && draft.value) {
      const frozen = draft.value
      draft.value = undefined
      pending.value = frozen.snapshot_id
      try {
        const result = await activate(frozen, signal)
        signal.throwIfAborted()
        if (result?.publication?.id !== frozen.snapshot_id || result.snapshot_id !== frozen.snapshot_id ||
            result.publication.state !== 'active' || result.publication.target !== frozen.target ||
            result.snapshot_digest !== frozen.snapshot_digest || result.content_digest !== frozen.content_digest ||
            result.publication.content_digest !== frozen.content_digest || result.publication.snapshot_digest !== frozen.snapshot_digest ||
            !result.raw_token || result.export_url !== `/publish/v1/${frozen.snapshot_id}?token=${result.raw_token}`) throw invalidResponse()
        detail.value = result.publication
        token = result.raw_token
        canCopy.value = true
      } catch (cause) {
        signal.throwIfAborted()
        await verify(frozen.snapshot_id, signal)
        throw cause
      }
      await verify(frozen.snapshot_id,signal)
    } else if (intent === 'revoke' && detail.value?.state === 'active') {
      forget()
      pending.value = detail.value.id
      await revoke(pending.value, 'publication', signal)
      signal.throwIfAborted()
      await verify(pending.value,signal)
    }
  })
}
function copy() {
  void run(async signal => {
    const { public_base_url } = await api.get<{public_base_url:string}>('/api/v1/settings/public-base-url', {signal})
    signal.throwIfAborted()
    if (!token || detail.value?.state !== 'active' || typeof public_base_url !== 'string') throw invalidResponse()
    message.value = ''
    const copied = await copyClient(public_base_url, `/publish/v1/${detail.value.id}?token=${encodeURIComponent(token)}`)
    signal.throwIfAborted()
    if (copied) message.value = t('链接已复制，请安全保存。','Link copied. Keep it secure.')
  })
}
</script>

<template>
  <PageHeader :title="detail ? t('冻结发布详情','Frozen publication') : t('新建冻结发布','New frozen publication')"
    :description="t('先保存配置，再预检和生成草稿。激活只使用这份草稿，不重新编译。','Save changes first. Preflight and render a draft. Activation uses those exact bytes without recompiling.')">
    <button v-if="detail || pending" :disabled="busy" @click="reread">{{ t('重读状态','Read status') }}</button>
  </PageHeader>
  <div class="stack">
    <Notice v-if="error" tone="error">{{ error }}</Notice>
    <Notice v-if="pending && !busy" tone="warning" @retry="reread">{{ t('未确认最终状态，只重读，不重复提交。','State unconfirmed. Retry reading, not submitting.') }} {{ pending }}</Notice>
    <Notice v-if="busy">{{ t('正在处理，请稍候…','Working…') }}</Notice>
    <template v-if="props.id === 'new' && !detail && !pending">
      <section class="section stack">
        <div class="grid">
          <label class="field">{{ t('目标客户端','Client') }}
            <select v-model="target" :disabled="busy" @change="reset(); prune=false">
              <option v-for="opt in targets" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </label>
          <div class="field">{{ t('可导出协议','Supported protocols') }}<span class="muted">{{ current.protocols }}</span></div>
        </div>
        <p>{{ target === 'mihomo' ? t('完整 YAML 配置，含适用的 DNS、策略组、分流规则和代理链。','Full YAML with applicable DNS, groups, routing rules and chains.') : t('仅导出兼容节点，不含 DNS、策略组与规则。代理链可能阻止生成。','Compatible nodes only; no DNS, groups or rules. Chains may block generation.') }}</p>
        <label v-if="target==='mihomo'" class="row"><input v-model="prune" type="checkbox" :disabled="busy" @change="reset">{{ t('仅本次移除不可用的可选组','Prune unavailable optional groups for this draft only') }}</label>
        <div class="row"><button data-prepare :class="{primary:!draft}" :disabled="busy" @click="generate">{{ draft ? t('重新生成草稿','Regenerate draft') : t('预检并生成草稿','Preflight and render draft') }}</button></div>
      </section>
    </template>
    <template v-if="receipt">
      <h2>{{ stateName(detail?.state ?? 'draft') }} · {{ targetName(receipt.target) }}</h2>
      <div class="grid">
        <div class="field">{{ t('发布 ID','Publication ID') }}<LongText :text="draft?.snapshot_id ?? detail?.id ?? ''" /></div>
        <div class="field">{{ t('文件','File') }}<LongText :text="receipt.filename ?? '—'" /></div>
        <div class="field">{{ t('内容摘要','Content digest') }}<LongText :text="receipt.content_digest ?? '—'" /></div>
        <div class="field">{{ t('快照摘要','Snapshot digest') }}<LongText :text="receipt.snapshot_digest" /></div>
      </div>
      <p v-if="counts" class="mono">{{ t('原始 / 准入 / 全局筛选后 / 组筛选后','Raw / admitted / after global / after group filters') }}: {{ counts.raw_total ?? '—' }} / {{ counts.admitted_total ?? '—' }} / {{ counts.global_filtered_total ?? '—' }} / {{ counts.group_filtered_total ?? '—' }}</p>
      <div v-if="draft" class="stack">
        <p>{{ t('配置正文包含节点凭据。下载仅供安全环境核对。','The configuration contains node credentials. Download only in a trusted environment.') }}</p>
        <div class="row">
          <button :disabled="busy" @click="download">{{ t('下载本次预览','Download preview') }}</button>
          <button class="primary" data-activate :disabled="busy" @click="action='activate'">{{ t('激活冻结草稿','Activate draft') }}</button>
        </div>
      </div>
      <template v-if="detail && !pending">
        <p>{{ t('创建于','Created') }} {{ detail.created_at }} <span v-if="detail.revoked_at"> · {{ t('撤销于','Revoked') }} {{ detail.revoked_at }}</span></p>
        <Notice v-if="canCopy" tone="warning">{{ t('专属凭据仅本次返回。关闭或离开后无法再复制，切勿公开。','The dedicated credential is returned once. Copy it before dismissing or leaving. Keep it private.') }}</Notice>
        <div v-if="detail.state==='active'" class="row">
          <button v-if="canCopy" class="primary" :disabled="busy" @click="copy">{{ t('复制专属链接','Copy dedicated link') }}</button>
          <button v-if="canCopy" :disabled="busy" @click="forget">{{ t('清除凭据','Forget credential') }}</button>
          <button class="danger" :disabled="busy" @click="action='revoke'">{{ t('撤销发布','Revoke publication') }}</button>
        </div>
        <Notice v-if="message" tone="success">{{ message }}</Notice>
      </template>
    </template>
    <Findings :manifest="receipt?.manifest" :diagnostics="findings.length ? findings : draft?.diagnostics" />
  </div>
  <Overlay :open="!!action" kind="dialog" :title="action==='activate' ? t('激活这份草稿？','Activate this draft?') : t('撤销此发布？','Revoke this publication?')" @close="action=undefined">
    <p>{{ action==='activate' ? t('只激活所示快照。其他发布不变，客户端需更换链接。','Only this snapshot will be activated. Other publications remain unchanged. Clients need the new URL.') : t('此版本的所有客户端将无法继续拉取，其他发布和实时链接不受影响。无法撤回。','All clients of this version lose access permanently. Other publications and live links are unaffected.') }}</p>
    <template #footer><button @click="action=undefined">{{ t('取消','Cancel') }}</button><button :class="action==='activate'?'primary':'danger'" @click="confirmAction">{{ action==='activate'?t('确认激活','Activate'):t('确认撤销','Revoke') }}</button></template>
  </Overlay>
</template>
