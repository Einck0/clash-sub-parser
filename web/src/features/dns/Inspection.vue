<script setup lang="ts">
import { t } from '@/locale'
import { stateLabel, reason } from './evidence'
import { format, type Value } from './document'
import type { Probe } from './editor'

defineProps<{
  saved: Probe
  draft?: Probe
  dirty: boolean
  enabled: boolean
  changes: { key: string; before?: Value; after?: Value }[]
}>()
const emit = defineEmits<{ locate: [key: string] }>()
const repr = (value?: Value) => value === undefined ? t('未指定', 'Unspecified') : format(value)
</script>

<template>
  <div class="stack">
    <h2>{{ t('作用范围与验证', 'Scope and validation') }}</h2>
    <div class="summary">
      <strong>{{ t('探针', 'Probes') }} · {{ stateLabel(draft ?? (dirty ? undefined : saved)) }}</strong>
      <p v-if="dirty && !draft">{{ t('校验后查看当前草稿的探针计划。', 'Validate to inspect the plan for this draft.') }}</p>
      <p v-if="!enabled">{{ t('关闭后探针使用自动解析，保留文档。', 'Probes use automatic resolution while disabled. The document is retained.') }}</p>
      <p v-else-if="saved.source === 'default' && !draft">{{ t('系统默认值尚未保存，探针使用自动解析。', 'Unsaved defaults use automatic probe resolution.') }}</p>
      <p class="muted">{{ t('校验不发起 DNS 查询，不代表工作进程已启动。', 'Validation does not query DNS or start a worker.') }}</p>
    </div>
    <details v-for="item in (draft ? [draft, saved] : [saved])" :key="item === draft ? 'draft' : 'base'" :open="item === draft || !draft && !dirty">
      <summary>{{ item === draft ? t('草稿计划', 'Draft plan') : `${t('当前版本', 'Current revision')} ${item.settings_revision}` }} · {{ stateLabel(item) }}</summary>
      <div v-for="(d, index) in item.diagnostics" :key="index" class="diagnostic">
        <button class="ghost" @click="emit('locate', d.field)">{{ t('定位', 'Locate') }} · {{ d.field }}</button>
        <p>{{ reason(d.code) }}</p><code>{{ d.code }}</code>
      </div>
      <dl>
        <dt>{{ t('证据来源', 'Evidence source') }}</dt><dd>{{ item.source }}</dd>
        <template v-if="item.generation">
          <dt>{{ t('运行代次', 'Generation') }}</dt><dd>{{ item.generation }}</dd>
        </template>
        <dt>{{ t('节点地址', 'Node address') }}</dt><dd>{{ item.node_source || '—' }}</dd>
        <dt>{{ t('引导解析', 'Bootstrap') }}</dt><dd>{{ item.bootstrap_source || '—' }}</dd>
        <dt>{{ t('目标地址', 'Target resolution') }}</dt><dd>{{ item.target_resolution === 'remote_except_l3' ? t('通常远端解析，三层隧道除外', 'Remote except for L3 tunnels') : item.target_resolution || '—' }}</dd>
        <dt>{{ t('计划字段', 'Plan fields') }}</dt><dd>{{ item.active_fields?.join(', ') || '—' }}</dd>
        <dt>{{ t('仅导出字段', 'Export only') }}</dt><dd>{{ item.export_only_fields?.join(', ') || '—' }}</dd>
      </dl>
    </details>
    <div class="summary">
      <strong>Mihomo</strong>
      <p>{{ t('生成配置时按原顺序写入完整 DNS 映射。探针不适用不阻止保存，也不代表客户端一定支持。', 'Generation includes the full ordered DNS mapping. Probe limitations do not block saving or guarantee client support.') }}</p>
      <p class="muted">{{ t('保存后请在 Mihomo 预览中核对，客户端更新订阅后使用。', 'After saving, check the Mihomo preview and refresh the subscription in your client.') }}</p>
    </div>
    <div class="summary">
      <strong>{{ t('与基线的差异', 'Changes from baseline') }} · {{ changes.length }}</strong>
      <p v-if="!changes.length" class="muted">{{ dirty ? t('未检测到字段变化，请核对 YAML 原文。', 'No field differences detected. Check the source YAML.') : t('无更改', 'No changes') }}</p>
      <details v-for="change in changes" :key="change.key">
        <summary>{{ change.key }}</summary>
        <span class="muted">{{ t('原值', 'Before') }}</span><pre>{{ repr(change.before) }}</pre>
        <span class="muted">{{ t('草稿', 'Draft') }}</span><pre>{{ repr(change.after) }}</pre>
      </details>
    </div>
  </div>
</template>

<style scoped>
.summary { display:grid; gap:8px; min-width:0 }
.summary + .summary { border-top:1px solid var(--line); padding-top:16px }
.summary strong { font-size:1rem; font-weight:650 }
summary { min-height:44px; padding-block:12px; color:var(--accent); cursor:pointer }
details { border-top:1px solid var(--line) }
dl, .diagnostic { margin:0; display:grid; gap:4px; grid-template-columns:minmax(0,1fr) }
dt { margin-top:8px; color:var(--muted) }
dd,code { font-family:var(--mono) }
.diagnostic { margin-bottom:8px }
.diagnostic button { justify-self:start; padding-inline:0 }
pre { padding:8px; margin-bottom:8px; background:var(--bg); max-height:18rem; overflow:auto; white-space:pre-wrap }
</style>
