<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { t } from '@/locale'
import { LongText, Notice } from '@/ui'
import { prepare, targets, type Preview } from './delivery'
import Findings from './Findings.vue'
import { useOperation } from './useOperation'

const client = ref<HTMLSelectElement>()
const target = ref('mihomo'), prune = ref(false)
const current = computed(() => targets.find(x => x.value === target.value)!)
const result = shallowRef<Preview>()
const counts = computed(() => result.value?.filter_counts)
const { busy, run, invalidate, error, findings } = useOperation(() => { result.value = undefined })
function focusClient() { client.value?.focus() }
defineExpose({ focusClient })

watch(target, () => { invalidate(); prune.value = false }, { flush:'sync' })
watch(prune, invalidate, { flush:'sync' })
function close() {
  invalidate()
  focusClient()
}
function generate() {
  if (busy.value) return
  result.value = undefined
  void run(async signal => {
    const response = await prepare(target.value, prune.value, signal)
    signal.throwIfAborted()
    result.value = response
  })
}
function download() {
  const file = result.value
  if (!file) return
  const link = document.createElement('a')
  link.download = /^[\w.-]+\.(yaml|json|conf|txt)$/i.test(file.filename) ? file.filename : `${file.target}.txt`
  const url = URL.createObjectURL(new Blob([file.content], { type:'application/octet-stream' }))
  try { link.href = url; link.click() } finally { URL.revokeObjectURL(url) }
}
</script>

<template>
  <section class="csp-panel stack preview" aria-labelledby="preview-heading">
    <div class="csp-head">
      <h2 id="preview-heading">{{ t('即时预览','Instant preview') }}</h2>
      <button v-if="busy || result || error" data-close-preview class="ghost" @click="close">
        {{ busy ? t('取消生成','Cancel generation') : t('关闭预览','Close preview') }}
      </button>
    </div>
    <div class="settings">
      <label class="field">{{ t('目标客户端','Target client') }}
        <select ref="client" v-model="target">
          <option v-for="option in targets" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
      </label>
      <div class="field">
        <strong>{{ target === 'mihomo' ? t('完整 YAML，含适用的 DNS、策略组、规则和代理链。','Full YAML with applicable DNS, groups, rules and chains.') : t('仅含兼容节点，不含 DNS、策略组和规则。代理链可能阻止生成。','Compatible nodes only. No DNS, groups or rules. Chains may block generation.') }}</strong>
        <span class="muted">{{ t('支持协议','Protocols') }} · {{ current.protocols }}</span>
      </div>
    </div>
    <label v-if="target==='mihomo'"><input v-model="prune" type="checkbox">{{ t('仅本次移除不可用的可选组','Prune unavailable optional groups for this preview only') }}</label>
    <div class="row actions">
      <button data-prepare :class="{ primary:!result }" :aria-disabled="busy" @click="generate">
        {{ result ? t('重新生成','Regenerate') : t('预检并预览','Preflight & preview') }}
      </button>
      <button v-if="result" data-download class="primary" @click="download">{{ t('下载本次预览','Download preview') }}</button>
      <span v-if="busy" role="status">{{ t('正在检查并生成配置…','Checking and rendering configuration…') }}</span>
      <span v-else class="muted">{{ t('配置含节点凭据，请在可信环境查看和下载。','The file contains node credentials. View or download it only in a trusted environment.') }}</span>
    </div>
    <Notice v-if="error" tone="error" @retry="generate">{{ error }}</Notice>
    <template v-if="result">
      <div class="stack output csp-changed">
        <div class="csp-head">
          <h3>{{ current.label }} · {{ result.filename }}</h3>
          <span class="muted" role="status">{{ t('已生成，下载使用此处的内容。','Ready. Download saves the content shown here.') }}</span>
        </div>
        <pre tabindex="0" :aria-label="t('配置正文','Configuration content')" dir="ltr">{{ result.content }}</pre>
        <div class="digests">
          <div class="field">{{ t('内容摘要','Content digest') }}<LongText :text="result.content_digest" /></div>
          <div class="field">{{ t('输入摘要','Input digest') }}<LongText :text="result.snapshot_digest" /></div>
        </div>
        <dl v-if="counts">
          <div><dt>{{ t('原始节点','Raw nodes') }}</dt><dd>{{ counts.raw_total ?? '—' }}</dd></div>
          <div><dt>{{ t('准入','Admitted') }}</dt><dd>{{ counts.admitted_total ?? '—' }}</dd></div>
          <div><dt>{{ t('全局筛选后','After global filters') }}</dt><dd>{{ counts.global_filtered_total ?? '—' }}</dd></div>
          <div><dt>{{ t('组筛选后','After group filters') }}</dt><dd>{{ counts.group_filtered_total ?? '—' }}</dd></div>
        </dl>
      </div>
    </template>
    <Findings :manifest="result?.manifest" :diagnostics="findings.length ? findings : result?.diagnostics" />
  </section>
</template>

<style scoped>
.preview { border-radius:16px }
.settings, .digests, dl { display:grid; gap:16px; grid-template-columns:repeat(auto-fit,minmax(min(100%,16rem),1fr)) }
.settings { align-items:center }
.actions span { flex:1 1 18rem; font-size:.875rem }
select { scroll-margin-top:calc(var(--bar) + 6rem) }
.output { border-top:1px solid var(--line); padding-top:16px }
pre { margin:0; padding:16px; border-radius:10px; background:var(--bg); max-height:50vh; overflow:auto; overflow-wrap:anywhere; font: .875rem/1.6 var(--mono); user-select:text }
dl { margin:0; grid-template-columns:repeat(auto-fit,minmax(min(100%,9rem),1fr)) }
dt { color:var(--muted); font-size:.875rem }
dd { margin:4px 0 0; font-size:1.25rem; font-weight:650 }
@media (min-width: 800px) { .settings { grid-template-columns:minmax(12rem,1fr) minmax(0,3fr); gap:24px } }
</style>
