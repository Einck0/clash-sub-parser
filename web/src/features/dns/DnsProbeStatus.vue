<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales/redesign'
import type { ProbeDNSStatus } from './dnsTypes'
import { probeDiagnosticField, probeDiagnosticMessage, publicProbeFields } from './dnsProbe'

const props = defineProps<{
  probe: ProbeDNSStatus | null | undefined
  context: 'saved' | 'preview'
  revision?: number
  stale?: boolean
}>()

const generation = computed(() => {
  const value = props.probe?.generation
  // This is the contract's public opaque generation ID; never derive it from
  // revision, timestamps or the draft's local request counter.
  return typeof value === 'string' && value.trim() ? value : null
})
const revision = computed(() => {
  const value = props.probe?.settings_revision
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null
})
const baselineSource = computed(() => props.probe?.source === 'saved' || props.probe?.source === 'default')
const matchingRevision = computed(() => baselineSource.value && revision.value !== null && revision.value === props.revision)
const ready = computed(() => props.context === 'saved' && matchingRevision.value && generation.value !== null && props.probe?.state === 'ready')
const stateText = computed(() => {
  if (!props.probe) return uiText('尚无探针证据', 'No probe evidence available')
  switch (props.probe.state) {
    case 'not_started': return uiText('配置预检通过 · 探针尚未启动', 'Configuration preflight passed · probe not started')
    case 'pending': return props.context === 'preview' ? uiText('草稿预检不代表运行', 'Draft preflight is not runtime evidence') : uiText('等待应用 · 尚未就绪', 'Pending application · not ready')
    case 'ready': return ready.value ? uiText('匹配版本已就绪', 'Matching revision ready') : uiText('尚未确认匹配的运行代际', 'No matching runtime generation confirmed')
    case 'invalid': return uiText('探针配置无效', 'Invalid probe configuration')
    case 'unsupported': return uiText('探针能力暂不支持', 'Unsupported by the probe')
    case 'unavailable': return uiText('探针不可用 · 未执行', 'Probe unavailable · not executed')
    default: return uiText('探针状态未知', 'Unknown probe state')
  }
})
const sourceText = computed(() => {
  switch (props.probe?.source) {
    case 'default': return uiText('内置默认值 · 尚未保存', 'Built-in defaults · not saved')
    case 'saved': return uiText('已保存配置', 'Saved configuration')
    case 'draft': return uiText('当前草稿 · 尚未保存', 'Current draft · not saved')
    default: return uiText('来源未知', 'Unknown source')
  }
})
const nodeSource = computed(() => {
  switch (props.probe?.node_source) {
    case 'proxy-server-nameserver': return 'proxy-server-nameserver'
    case 'nameserver': return 'nameserver'
    case 'auto': return uiText('auto · 自动解析', 'auto · automatic resolution')
    default: return uiText('未知', 'Unknown')
  }
})
const bootstrapSource = computed(() => {
  switch (props.probe?.bootstrap_source) {
    case 'default-nameserver': return 'default-nameserver'
    case 'auto': return uiText('auto · 自动解析', 'auto · automatic resolution')
    default: return uiText('未知', 'Unknown')
  }
})
const activeFields = computed(() => publicProbeFields(props.probe?.active_fields))
const exportFields = computed(() => publicProbeFields(props.probe?.export_only_fields))
const diagnostics = computed(() => {
  const values = props.probe?.diagnostics
  return Array.isArray(values) ? values.slice(0, 64) : []
})
</script>

<template>
  <section class="rounded-xl border border-base-300 bg-base-100 p-3 sm:p-4 min-w-0 space-y-3" :data-testid="`dns-probe-${context}`" :aria-label="context === 'preview' ? uiText('草稿探针能力预检', 'Draft probe capability preflight') : uiText('服务器基线探针证据', 'Server baseline probe evidence')">
    <div class="flex flex-wrap items-start justify-between gap-2">
      <h2 class="text-sm font-semibold">{{ context === 'preview' ? uiText('草稿探针能力预检 · 未保存', 'Draft probe preflight · not saved') : uiText('服务器基线 · 探针配置与运行证据', 'Server baseline · probe configuration and runtime evidence') }}</h2>
      <span class="text-xs font-medium break-words" :class="ready ? 'text-success' : 'text-base-content/75'" :data-testid="`dns-probe-${context}-state`">{{ stateText }}</span>
    </div>
    <p v-if="stale" class="text-xs text-warning" data-testid="dns-probe-preview-stale">{{ uiText('草稿已变更：下方能力预检已过时，重新预览后再判断。', 'Draft changed: this preflight is stale. Preview again before using it.') }}</p>
    <dl class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-2 text-xs min-w-0">
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('证据来源', 'Evidence source') }}</dt><dd class="mt-0.5 break-words">{{ sourceText }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('设置修订号 / 运行代际', 'Settings revision / runtime generation') }}</dt><dd class="mt-0.5 break-all font-mono">{{ context === 'preview' || probe?.source === 'draft' ? uiText('未保存（非服务器修订号）', 'Unsaved (not a server revision)') : revision === null ? '—' : `rev ${revision}` }} / {{ context === 'preview' ? '—' : generation ?? '—' }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('节点地址 / 动态 ECH 来源', 'Node address / dynamic ECH source') }}</dt><dd class="mt-0.5 break-words [overflow-wrap:anywhere]">{{ nodeSource }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('上游域名引导来源', 'Upstream hostname bootstrap source') }}</dt><dd class="mt-0.5 break-words [overflow-wrap:anywhere]">{{ bootstrapSource }}</dd></div>
    </dl>
    <p v-if="context === 'saved' && baselineSource && !matchingRevision" class="text-xs text-warning">{{ uiText('证据修订号与服务器基线不匹配，不能据此认定已应用。', 'Evidence revision does not match the server baseline; application is not confirmed.') }}</p>
    <p class="text-xs text-base-content/65">{{ context === 'preview' ? uiText('预检只描述此版草稿的配置投影；不会启动探针、保存配置或改变当前运行。', 'Preflight only describes this draft projection; it does not start a probe, save settings or change the current runtime.') : uiText('仅显示服务器本次返回的证据；保存或预检成功不等于运行就绪，就绪也不证明 DNS、ECH 或节点联网成功。', 'Evidence is from this server response only. Saving or preflight success is not runtime readiness; readiness does not prove DNS, ECH or node connectivity.') }}</p>
    <p v-if="probe?.state === 'unsupported' || probe?.state === 'invalid' || probe?.state === 'unavailable'" class="text-xs text-warning" :data-testid="`dns-probe-${context}-limitation`">{{ uiText('探针限制不阻止合法的客户端配置保存或导出；不支持的配置会原样保留，不能据此判定节点不健康。', 'Probe limitations do not block saving or exporting valid client configuration. Unsupported settings are preserved and do not establish an unhealthy node.') }}</p>
    <ul v-if="diagnostics.length" class="text-xs space-y-1 list-disc pl-4" :data-testid="`dns-probe-${context}-diagnostics`">
      <li v-for="(diagnostic, index) in diagnostics" :key="index" class="break-words [overflow-wrap:anywhere]"><span class="font-medium">{{ probeDiagnosticField(diagnostic.field) }}</span>: {{ probeDiagnosticMessage(diagnostic.code) }}</li>
    </ul>
    <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
      <div class="min-w-0" :data-testid="`dns-probe-${context}-active`"><h3 class="font-medium">{{ uiText('参与探针投影的字段', 'Fields in the probe projection') }}</h3><p class="text-base-content/60 mb-1">{{ uiText('非网络成功证据；仍受上述诊断限制。', 'Not network-success evidence; diagnostics still apply.') }}</p><p class="break-words [overflow-wrap:anywhere] font-mono">{{ activeFields.join(', ') || uiText('无显式字段', 'No explicit fields') }}</p></div>
      <div class="min-w-0" :data-testid="`dns-probe-${context}-export-only`"><h3 class="font-medium">{{ uiText('仅客户端导出字段', 'Client-export-only fields') }}</h3><p class="text-base-content/60 mb-1">{{ uiText('保留导出，不作用于 CSP 探针。', 'Preserved for export; not applied to CSP probes.') }}</p><p class="break-words [overflow-wrap:anywhere] font-mono">{{ exportFields.join(', ') || uiText('无显式字段', 'No explicit fields') }}</p></div>
    </div>
    <p v-if="probe?.target_resolution === 'remote_except_l3'" class="text-xs text-base-content/65" :data-testid="`dns-probe-${context}-target`">{{ uiText('普通代理目标域名仍由远端解析。WireGuard 等 L3 协议例外：节点显式 DNS 经隧道，否则使用本地 main 解析；direct-nameserver 仅用于核心真正的 DIRECT 消费者。', 'Ordinary proxy target domains remain remotely resolved. L3 protocols such as WireGuard are exceptions: explicit node DNS uses the tunnel; otherwise local main resolution applies. direct-nameserver only affects genuine core DIRECT consumers.') }}</p>
  </section>
</template>
