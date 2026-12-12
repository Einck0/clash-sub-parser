<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowPathIcon,
  BoltIcon,
  EyeIcon,
  EyeSlashIcon,
  ExclamationTriangleIcon,
} from '@heroicons/vue/24/outline'
import DrawerCard from '../../ui/DrawerCard.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import StatusBadge from '../../ui/StatusBadge.vue'
import NodeSpeedResult from './NodeSpeedResult.vue'
import NodeTargetCompatibility from './NodeTargetCompatibility.vue'
import { displayName, displayText } from '../../utils/displayNames'
import NodeSourceHistoryPanel from './NodeSourceHistoryPanel.vue'
import type { NodeSourceHistoryData } from './sourceHistoryTypes'
import { formatCurrentResultReason, formatRelativeTime, parseRedactedSummary, probeKindLabel, probeVerdictLabel, riskSourceLabel, type ProbeKind } from '../probes/probeTypes'
import {
  extractCapabilityDetail,
  formatNodeLatency,
  getNodePlatformBadges,
  getNodeSpeedBadge,
  nodeCapabilityLabel,
  nodeHealthBadge,
  nodeHealthDiagnostic,
  nodeLatencyTone,
  nodeRiskBadge,
  nodeRiskTypeLabel,
  renderNodePreview,
  nodeProbeEligibility,
  nodeProbeUnavailableReason,
  type NormalizedNode,
} from './nodeView'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'

const props = defineProps<{
  modelValue: boolean
  node: NormalizedNode | null
  sourceHistory: NodeSourceHistoryData | null
  loadingSourceHistory: boolean
  sourceHistoryError: string
  probeState: 'probing' | 'queued' | 'idle'
  probePending?: boolean
  manualActionBusy?: boolean
  probeKindPending?: ProbeKind
  resultRefreshPending?: boolean
  resultRefreshFailed?: boolean
  probeRunState?: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'expired'
  probeFeedback: string
  savingConnection: boolean
  loadingDetail?: boolean
  detailStale?: boolean
  detailErrorMessage?: string
  speedBusy?: boolean
  speedDisabled?: boolean
  speedFailed?: boolean
  speedFeedback?: string
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'probe-node', node: NormalizedNode): void
  (e: 'probe-kind', node: NormalizedNode, kind: ProbeKind): void
  (e: 'speed-node', node: NormalizedNode): void
  (e: 'retry-source-history'): void
  (e: 'retry-detail', logicalId: string): void
  (
    e: 'save-connection',
    payload: {
      draft: any
      onSuccess: (node: NormalizedNode) => void
      onError: (err: string) => void
    }
  ): void
}>()

const detailSection = ref('status')
const revealCredentials = ref(false)
const credentialType = computed(() => revealCredentials.value ? 'text' : 'password')
const previewDetails = ref<HTMLDetailsElement | null>(null)
watch([detailSection, () => props.modelValue, () => props.node?.logicalId], () => {
  revealCredentials.value = false
  if (previewDetails.value) previewDetails.value.open = false
})
const detailSections = computed(() => [
  { id: 'status', label: uiText('检测结果', 'Results') },
  { id: 'connection', label: uiText('连接', 'Connection') },
  { id: 'sources', label: uiText('来源与历史', 'Sources & history') },
  { id: 'export', label: uiText('客户端兼容', 'Client support') },
])
const eligibility = computed(() => nodeProbeEligibility(props.node))
const individualKinds: ProbeKind[] = ['baseline', 'geo', 'streaming', 'ai', 'ip_risk', 'speed']
const individualBusy = computed(() => Boolean(props.manualActionBusy || props.probePending || props.speedBusy || props.probeKindPending || props.probeState !== 'idle' || props.probeRunState === 'queued' || props.probeRunState === 'running'))
watch([() => props.node?.logicalId, () => props.modelValue], () => { detailSection.value = 'status' })
const baselineEvidence = computed(() => props.node ? extractCapabilityDetail(props.node, 'baseline') : null)
const riskEvidence = computed(() => props.node ? extractCapabilityDetail(props.node, 'ip_risk') : null)
const baselineExplanation = computed(() => formatCurrentResultReason(baselineEvidence.value?.reason || parseRedactedSummary(baselineEvidence.value?.summary || '').reason))
const riskExplanation = computed(() => formatCurrentResultReason(riskEvidence.value?.reason || parseRedactedSummary(riskEvidence.value?.summary || '').reason))
const speedBadge = computed(() => props.node && !props.speedBusy && !props.speedFailed ? getNodeSpeedBadge(props.node) : null)
const previewTarget = ref<'mihomo' | 'singbox'>('mihomo')
const connectionError = ref('')
const connectionSaved = ref(false)
const draftBaseline = ref('')
const draftEntityId = ref('')
const optionalConnectionBaseline = ref<{ sni: string; alpn: string[] }>({ sni: '', alpn: [] })
let draftSession = 0
let needsDraftInitialization = true
const discardAction = ref<'close' | 'reload' | null>(null)
const draftSnapshot = computed(() => JSON.stringify([
  draftDisplayName.value, draftServer.value, draftPort.value, draftWgLocalAddress.value,
  draftWgPublicKey.value, draftWgPrivateKey.value, draftWgPreSharedKey.value, draftWgMtu.value,
  draftWgDns.value, draftWgReserved.value, draftUuid.value, draftPassword.value, draftMethod.value,
  draftCongestionControl.value, draftUdpRelayMode.value, draftAlpn.value, draftSni.value, draftDisableSni.value,
]))
const dirty = computed(() => draftBaseline.value !== draftSnapshot.value)
const guardedDirty = computed(() =>
  props.modelValue && !!props.node && draftEntityId.value === props.node.logicalId && dirty.value
)
const { confirmDiscard: confirmNavigationDiscard } = useUnsavedChanges(guardedDirty)
function confirmNavigation() {
  return !props.savingConnection && confirmNavigationDiscard()
}

// Plaintext Connection Draft Fields
const draftDisplayName = ref('')
const draftServer = ref('')
const draftPort = ref<number>(0)
// WireGuard fields
const draftWgLocalAddress = ref('')
const draftWgPublicKey = ref('')
const draftWgPrivateKey = ref('')
const draftWgPreSharedKey = ref('')
const draftWgMtu = ref<number | undefined>(undefined)
const draftWgDns = ref('')
const draftWgReserved = ref('')
// TUIC / Generic protocol fields
const draftUuid = ref('')
const draftPassword = ref('')
const draftMethod = ref('')
const draftCongestionControl = ref('')
const draftUdpRelayMode = ref('')
const draftAlpn = ref('')
const draftSni = ref('')
const draftDisableSni = ref(false)

function syncDraftFromNode(node: NormalizedNode) {
  revealCredentials.value = false
  draftSession++
  connectionError.value = ''
  connectionSaved.value = false
  draftDisplayName.value = node.displayName
  draftServer.value = node.connection.server
  draftPort.value = node.connection.port
  draftWgLocalAddress.value = node.connection.localAddress.join(', ')
  draftWgPublicKey.value = node.connection.publicKey
  draftWgPrivateKey.value = node.connection.privateKey
  draftWgPreSharedKey.value = node.connection.preSharedKey
  draftWgMtu.value = node.connection.mtu
  draftWgDns.value = node.connection.dns.join(', ')
  draftWgReserved.value = node.connection.reserved.join(', ')
  draftUuid.value = node.connection.uuid
  draftPassword.value = node.connection.password
  draftMethod.value = node.connection.method || ''
  draftCongestionControl.value = node.connection.congestionControl
  draftUdpRelayMode.value = node.connection.udpRelayMode
  draftAlpn.value = node.connection.alpn.join(', ')
  draftSni.value = node.connection.sni
  optionalConnectionBaseline.value = { sni: node.connection.sni, alpn: [...node.connection.alpn] }
  draftDisableSni.value = node.connection.disableSni
  draftEntityId.value = node.logicalId
  draftBaseline.value = draftSnapshot.value
}

watch(
  () => [props.node?.logicalId, props.modelValue, props.loadingDetail] as const,
  ([logicalId, open, loading], previous) => {
    if (logicalId !== draftEntityId.value || (open && !previous?.[1])) needsDraftInitialization = true
    if (props.node && !loading && needsDraftInitialization) {
      syncDraftFromNode(props.node)
      needsDraftInitialization = false
      discardAction.value = null
    }
  },
  { immediate: true }
)

const previewNodeSnippet = computed(() => {
  if (!props.node) return ''
  return renderNodePreview(props.node, previewTarget.value)
})

function handleApplyConnectionUpdate() {
  if (!props.node || props.savingConnection) return
  const savingEntityId = props.node.logicalId
  const savingSession = draftSession
  const submittedSnapshot = draftSnapshot.value
  connectionError.value = ''
  connectionSaved.value = false

  const localAddress = draftWgLocalAddress.value
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
  const dns = draftWgDns.value
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
  const reserved = draftWgReserved.value
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => Number(s))
    .filter((n) => !Number.isNaN(n))
  const alpn = draftAlpn.value
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)

  const candidateDraft = {
    displayName: draftDisplayName.value,
    server: draftServer.value,
    port: Number(draftPort.value),
    localAddress,
    publicKey: draftWgPublicKey.value,
    privateKey: draftWgPrivateKey.value,
    preSharedKey: draftWgPreSharedKey.value,
    mtu: draftWgMtu.value ? Number(draftWgMtu.value) : undefined,
    dns,
    reserved,
    uuid: draftUuid.value,
    password: draftPassword.value,
    method: draftMethod.value,
    congestionControl: draftCongestionControl.value,
    udpRelayMode: draftUdpRelayMode.value,
    alpn: JSON.stringify(alpn) === JSON.stringify(optionalConnectionBaseline.value.alpn) ? undefined : alpn,
    sni: draftSni.value === optionalConnectionBaseline.value.sni ? undefined : draftSni.value,
    disableSni: draftDisableSni.value,
  }

  emit('save-connection', {
    draft: candidateDraft,
    onSuccess: (updatedNode) => {
      if (props.node?.logicalId !== savingEntityId || savingSession !== draftSession) return
      if (draftSnapshot.value === submittedSnapshot) syncDraftFromNode(updatedNode)
      connectionSaved.value = true
    },
    onError: (err) => {
      if (props.node?.logicalId === savingEntityId && savingSession === draftSession) connectionError.value = err
    },
  })
}

function requestClose() {
  if (props.savingConnection) return
  if (dirty.value) discardAction.value = 'close'
  else emit('update:modelValue', false)
}

function confirmDiscard() {
  const action = discardAction.value
  discardAction.value = null
  if (props.node) syncDraftFromNode(props.node)
  if (action === 'close') emit('update:modelValue', false)
}

defineExpose({ requestClose, confirmNavigation })
</script>

<template>
  <DrawerCard
    :model-value="modelValue"
    :title="node ? `${node.displayName} (${node.protocol.toUpperCase()})` : t('nodes.inspectNode')"
    width-class="max-w-3xl"
    @update:model-value="!$event && requestClose()"
  >
    <div v-if="node" data-testid="node-detail-drawer" class="detail space-y-4 text-[13px] min-w-0 [overflow-wrap:anywhere]">
      <!-- Stale / Detail Error Alert Banner with In-Place Retry -->
      <div
        v-if="detailStale"
        data-testid="node-detail-stale-banner"
        class="p-2.5 rounded-xl bg-warning/10 border border-warning/30 flex items-center justify-between gap-2 text-base-content"
      >
        <div class="flex items-center gap-2 min-w-0">
          <ExclamationTriangleIcon class="w-4 h-4 text-warning shrink-0" />
          <span class="break-words [overflow-wrap:anywhere]">
            {{ displayText(detailErrorMessage || uiText('最新节点详情未能成功刷新，当前展示列表缓存数据', 'Latest node details could not refresh; cached details are shown.')) }}
          </span>
        </div>
        <button
          type="button"
          data-testid="node-detail-retry-btn"
          class="btn btn-warning btn-xs shrink-0 gap-1"
          :disabled="loadingDetail"
          @click="emit('retry-detail', node.logicalId)"
        >
          <ArrowPathIcon class="w-3.5 h-3.5" :class="{ 'animate-spin': loadingDetail }" />
          <span>{{ loadingDetail ? uiText('刷新中…', 'Refreshing…') : uiText('重试', 'Retry') }}</span>
        </button>
      </div>

      <nav class="csp-tabs flex flex-wrap" :aria-label="uiText('节点详情分区', 'Node detail sections')">
        <button v-for="section in detailSections" :key="section.id" type="button" class="csp-tab flex-1" :data-testid="`node-section-${section.id}`" :class="{ 'csp-tab-active': detailSection === section.id }" :aria-pressed="detailSection === section.id" @click="detailSection = section.id">
          {{ section.label }}
          <span v-if="section.id === 'connection' && dirty" class="badge badge-warning badge-xs">{{ uiText('未保存', 'Unsaved') }}</span>
        </button>
      </nav>
      <p v-if="!eligibility.eligible" class="text-warning" role="status" data-testid="node-detail-eligibility">{{ nodeProbeUnavailableReason(node) }}</p>
      <div v-show="detailSection === 'status'" class="space-y-3">
      <!-- Real-Time Probe Telemetry & Single-Node Quick Probe Bar -->
      <div
        data-testid="node-drawer-probe-panel"
        class="space-y-4"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="csp-section-title">{{ uiText('节点检测与带宽状态', 'Probe and bandwidth status') }}</h3>
            <span v-if="node.lastProbedAt" class="text-xs text-[var(--csp-text-muted)]">
              {{ uiText('连通性检测', 'Connectivity checked') }}: {{ formatRelativeTime(node.lastProbedAt) }}
            </span>
          </div>
          <button
            type="button"
            data-testid="node-probe-btn"
            class="btn btn-primary btn-sm gap-1"
            :disabled="individualBusy || !eligibility.eligible || detailStale"
            :title="nodeProbeUnavailableReason(node)"
            @click="emit('probe-node', node)"
          >
            <BoltIcon class="w-3.5 h-3.5" />
            <span>{{ probePending ? uiText('提交中…', 'Submitting…') : uiText('普通检测', 'Probe node') }}</span>
          </button>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <p v-if="speedFeedback" class="w-full break-words [overflow-wrap:anywhere]" role="status">{{ displayText(speedFeedback) }}</p>
          <StatusBadge
            data-testid="node-drawer-health-badge"
            :label="`${uiText('健康', 'Health')}: ${nodeHealthBadge(node).label}`"
            :tone="nodeHealthBadge(node).tone"
          />
          <StatusBadge
            data-testid="node-drawer-latency-badge"
            :label="`${uiText('响应延迟', 'Latency')}: ${formatNodeLatency(node)}`"
            :tone="nodeLatencyTone(node)"
          />
          <StatusBadge v-if="speedBadge" :label="speedBadge.label" :tone="speedBadge.tone" />
          <template v-if="getNodePlatformBadges(node, 'streaming').length > 0">
            <StatusBadge
              v-for="badge in getNodePlatformBadges(node, 'streaming')"
              :key="`drawer-streaming-${badge.platform}`"
              :label="badge.label"
              :tone="badge.tone"
              :title="badge.tooltip"
            />
          </template>
          <StatusBadge
            v-else
            :label="`${uiText('流媒体', 'Streaming')}: ${nodeCapabilityLabel(node, 'streaming').label}`"
            :tone="nodeCapabilityLabel(node, 'streaming').tone"
          />
          <template v-if="getNodePlatformBadges(node, 'ai').length > 0">
            <StatusBadge
              v-for="badge in getNodePlatformBadges(node, 'ai')"
              :key="`drawer-ai-${badge.platform}`"
              :label="badge.label"
              :tone="badge.tone"
              :title="badge.tooltip"
            />
          </template>
          <StatusBadge
            v-else
            :label="`${uiText('AI 解锁', 'AI access')}: ${nodeCapabilityLabel(node, 'ai').label}`"
            :tone="nodeCapabilityLabel(node, 'ai').tone"
          />
          <StatusBadge
            data-testid="node-drawer-risk-badge"
            :label="`${uiText('IP 风险', 'IP risk')}: ${nodeRiskBadge(node).label}`"
            :tone="nodeRiskBadge(node).tone"
          />
          <span data-testid="node-drawer-risk-type" class="text-xs">{{ uiText('出口类型', 'Exit type') }}: {{ nodeRiskTypeLabel(node) }}</span>
          <NodeSpeedResult class="w-full" :node="node" :busy="speedBusy" :failed="speedFailed" />
        </div>

        <div
          v-if="probeState === 'idle' && nodeHealthDiagnostic(node)"
          data-testid="node-drawer-diagnostic-notice"
          class="rounded-md px-2.5 py-2 text-[11px] leading-relaxed border"
          :class="
            nodeHealthDiagnostic(node)?.isBlockedByPolicyOrConfig
              ? 'bg-warning/10 border-warning/30 text-warning'
              : 'bg-[var(--csp-surface)] border-[var(--csp-border)] text-base-content/80'
          "
        >
          <span class="font-semibold">{{ nodeHealthDiagnostic(node)?.shortLabel }}</span>
          <span v-if="nodeHealthDiagnostic(node)?.detail" class="break-words [overflow-wrap:anywhere]">：{{ displayText(nodeHealthDiagnostic(node)?.detail) }}</span>
        </div>

        <section class="space-y-2 pt-2" data-testid="node-single-checks" :aria-label="uiText('单项检测', 'Individual checks')">
          <h3 class="csp-section-title">{{ uiText('单项检测', 'Individual checks') }}</h3>
          <p class="text-xs text-[var(--csp-text-muted)]">{{ uiText('普通检测使用当前全局设置中的检测项。其他检查前会先验证基础连通性，不通过则跳过。带宽测速会消耗流量。', 'Default probes use the current global selection. Fresh connectivity is verified before other checks, which are skipped if it fails. Bandwidth measurement uses traffic.') }}</p>
          <ul class="divide-y divide-[var(--csp-border)]">
            <li v-for="kind in individualKinds" :key="kind" class="check-row grid grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)] items-center gap-3 py-2">
              <button v-if="kind === 'speed'" type="button" data-testid="node-drawer-speed-btn" class="btn btn-outline btn-sm h-auto min-h-8 whitespace-normal" :disabled="speedDisabled || individualBusy || !eligibility.eligible || detailStale" @click="emit('speed-node', node)">{{ speedBusy ? uiText('测速中…', 'Measuring…') : uiText('带宽测速', 'Bandwidth measurement') }}</button>
              <button v-else type="button" class="btn btn-outline btn-sm h-auto min-h-8 whitespace-normal" :data-testid="`node-check-${kind}`" :disabled="individualBusy || !eligibility.eligible || detailStale" :title="nodeProbeUnavailableReason(node)" @click="emit('probe-kind', node, kind)">
                {{ probeKindPending === kind ? uiText('提交中…', 'Submitting…') : probeKindLabel(kind) }}
              </button>
              <span v-if="node.capabilityDetails[kind]" :data-testid="`node-check-result-${kind}`" class="text-xs break-words [overflow-wrap:anywhere]">{{ nodeCapabilityLabel(node, kind).label }}</span>
              <span v-else class="text-xs text-[var(--csp-text-muted)]">{{ uiText('暂无记录', 'No record') }}</span>
            </li>
          </ul>
        </section>
        <details v-if="riskEvidence" data-testid="node-risk-evidence" class="border-t border-[var(--csp-border)] text-xs space-y-2">
          <summary class="cursor-pointer font-semibold">{{ uiText('风险与出口类型详情', 'Risk and exit type details') }}</summary>
          <p v-if="riskEvidence.stale" class="text-warning">{{ uiText('这是之前的检测记录，当前风险与出口类型尚未确认。', 'This is an earlier check; current risk and exit type are unconfirmed.') }}</p>
          <p>{{ uiText('检测结论', 'Recorded verdict') }}: {{ probeVerdictLabel(riskEvidence.verdict) }}</p>
          <p>{{ uiText('检测时间', 'Observed at') }}: {{ riskEvidence.observed_at || uiText('未知', 'Unknown') }}</p>
          <p data-testid="node-risk-evidence-source">{{ uiText('证据来源', 'Evidence source') }}: {{ riskSourceLabel(riskEvidence.risk_source) }}</p>
          <p v-if="riskExplanation">{{ uiText('原因', 'Reason') }}: {{ riskExplanation }}</p>
        </details>
        <details v-if="baselineEvidence" data-testid="node-baseline-evidence" class="border-t border-[var(--csp-border)] text-xs space-y-2">
          <summary class="cursor-pointer font-semibold">{{ uiText('基础连通记录', 'Connectivity record') }}</summary>
          <p v-if="baselineEvidence.stale" data-testid="node-baseline-not-current" class="text-base-content/65">{{ uiText('请重新检测以确认当前状态', 'Probe again to confirm the current status') }}</p>
          <p>{{ uiText('检测结论', 'Recorded verdict') }}: {{ probeVerdictLabel(baselineEvidence.verdict) }}</p>
          <p>{{ uiText('检测时间', 'Observed at') }}: {{ baselineEvidence.observed_at || uiText('未知', 'Unknown') }}</p>
          <p v-if="baselineExplanation">{{ uiText('说明', 'Explanation') }}: {{ baselineExplanation }}</p>
        </details>

        <p v-if="resultRefreshFailed" role="status" class="text-xs text-warning">{{ uiText('检测结果读取失败，请刷新重试。', 'Could not read check results. Refresh to retry.') }}</p>
        <p v-if="probeFeedback" data-testid="node-probe-feedback" class="text-[11px] text-primary font-medium">
          {{ displayText(probeFeedback) }}
        </p>
      </div>

      <!-- Platform Capabilities Breakdown (subcheck matrix) -->
      <div
        v-if="
          getNodePlatformBadges(node, 'streaming').length > 0 ||
          getNodePlatformBadges(node, 'ai').length > 0 ||
          speedBadge
        "
        class="csp-section space-y-2"
      >
        <div class="flex items-center justify-between">
          <span class="font-semibold text-xs text-primary">{{ t('nodes.platformMatrix') }}</span>
          <span v-if="speedBadge" class="font-mono text-[11px] opacity-75">
            {{ speedBadge.label }}
          </span>
        </div>
        <div
          data-testid="node-platform-matrix"
          class="grid gap-2 text-[11px] [grid-template-columns:repeat(auto-fit,minmax(min(100%,16rem),1fr))]"
        >
          <div
            v-for="badge in [
              ...getNodePlatformBadges(node, 'streaming'),
              ...getNodePlatformBadges(node, 'ai'),
            ]"
            :key="`matrix-${badge.platform}`"
            data-testid="node-platform-matrix-item"
            class="flex min-w-0 flex-col items-start gap-2 py-2 border-t border-[var(--csp-border)]"
          >
            <div data-testid="node-platform-matrix-metadata" class="min-w-0 w-full whitespace-normal [overflow-wrap:anywhere]">
              <span class="font-medium block">{{ badge.platform.toUpperCase() }}</span>
            </div>
            <StatusBadge
              class="min-w-0 max-w-full text-left [overflow-wrap:anywhere]"
              style="white-space: normal"
              :label="badge.label"
              :tone="badge.tone"
              :title="badge.tooltip"
            />
          </div>
        </div>
      </div>

      </div>
      <section v-show="detailSection === 'sources'" class="space-y-4" data-testid="node-source-details">
      <!-- Subscription Provenance & Reconcile Notice -->
      <div
        data-testid="node-reconcile-overwrite-notice"
        class="space-y-1"
      >
        <p class="font-semibold flex items-center justify-between gap-1.5">
          <span class="flex items-center gap-1.5">
            <ArrowPathIcon class="w-4 h-4 shrink-0 text-primary" />
            <span>{{ uiText('订阅同步', 'Subscription sync') }}</span>
          </span>

        </p>
        <p class="opacity-80 leading-relaxed">
          {{ uiText('连接修改立即应用于此节点。订阅下次刷新时，来源提供的连接参数可能覆盖这些修改。', 'Connection edits apply to this node. Its next subscription refresh may replace them with the source values.') }}
        </p>
        <p
          v-if="node.sources && node.sources.length > 0"
          data-testid="node-provenance-sources"
          class="font-mono text-[11px] opacity-80"
        >
          {{ uiText('来源订阅', 'Source subscriptions') }}: {{ sourceHistory?.current_sources?.map((source) => displayName(source.name, uiText('未知订阅', 'Unknown subscription'), source.subscription_id)).join(uiText('、', ', ')) || uiText('来源信息暂不可用，请查看下方来源历史', 'Source information is unavailable. See the source history below.') }}
        </p>
      </div>

      <!-- Dedicated Source Attribution & Provenance Panel -->
      <NodeSourceHistoryPanel
        :logical-id="node.logicalId"
        :source-history="sourceHistory"
        :loading="loadingSourceHistory"
        :error="sourceHistoryError"
        @retry="emit('retry-source-history')"
      />
      </section>

      <!-- Compiler Target Compatibility for this Node Protocol -->
      <NodeTargetCompatibility v-show="detailSection === 'export'" :node="node" class="csp-section" />

      <form
        v-show="detailSection === 'connection'"
        data-testid="node-connection-form"
        autocomplete="off"
        spellcheck="false"
        class="connection-editor space-y-4"
        @submit.prevent="handleApplyConnectionUpdate"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="csp-section-title">{{ t('nodes.connectionProfile') }}</h3>
          <div class="flex flex-wrap items-center gap-2">
            <span v-if="dirty" data-testid="node-connection-dirty" class="badge badge-warning badge-outline badge-sm">{{ uiText('未保存', 'Unsaved') }}</span>
            <button type="button" class="btn csp-btn-subtle btn-sm" data-testid="node-toggle-credentials" :aria-pressed="revealCredentials" :disabled="loadingDetail || savingConnection" @click="revealCredentials = !revealCredentials">
              <EyeSlashIcon v-if="revealCredentials" class="size-4" /><EyeIcon v-else class="size-4" />
              {{ revealCredentials ? uiText('隐藏凭据', 'Hide credentials') : uiText('显示凭据', 'Show credentials') }}
            </button>
            <button type="button" data-testid="node-reload-draft" class="btn btn-ghost btn-xs" :disabled="savingConnection" @click="dirty ? (discardAction = 'reload') : node && syncDraftFromNode(node)">{{ uiText('重载最新详情', 'Reload latest details') }}</button>
          </div>
        </div>
        <p class="text-xs text-[var(--csp-text-muted)]">{{ uiText('后台刷新只更新检测结果，不覆盖此处草稿。保存失败后可继续修改。', 'Background refreshes update probe results without overwriting this draft. Failed saves keep your edits.') }}</p>
        <p v-if="node.sources?.length" class="text-xs text-warning">{{ uiText('保存后立即生效。下次订阅刷新可能覆盖连接参数。', 'Changes take effect on save. The next subscription refresh may replace them.') }}</p>
        <fieldset v-if="node.logicalId === draftEntityId" :disabled="savingConnection || loadingDetail" class="space-y-3 min-w-0">
        <div class="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_8rem] gap-3">
          <div class="flex flex-col gap-1 sm:col-span-2">
            <label for="node-display-name-input" class="text-xs font-semibold">{{ uiText('节点显示名称', 'Node display name') }}</label>
            <input
              v-model="draftDisplayName"
              id="node-display-name-input"
              data-testid="node-display-name-input"
              class="input input-xs font-mono mt-1"
            />
          </div>
          <div class="flex flex-col gap-1 sm:col-span-1">
            <label for="node-server-input" class="text-xs font-semibold">{{ uiText('服务器地址 / IP', 'Server address / IP') }}</label>
            <input
              v-model="draftServer"
              id="node-server-input"
              data-testid="node-server-input"
              class="input input-xs font-mono mt-1"
            />
          </div>
          <div class="flex flex-col gap-1 sm:col-span-1">
            <label for="node-port-input" class="text-xs font-semibold">{{ uiText('端口', 'Port') }}</label>
            <input
              v-model.number="draftPort"
              id="node-port-input"
              data-testid="node-port-input"
              type="number"
              min="1"
              max="65535"
              class="input input-xs font-mono mt-1"
            />
          </div>
        </div>

        <!-- WireGuard Specific Fields -->
        <div v-if="node.protocol.toLowerCase() === 'wireguard'" class="space-y-2.5 pt-2 border-t border-base-300">
          <div class="csp-section-title">
            {{ uiText('WireGuard 端点与对端配置', 'WireGuard endpoint and peer configuration') }}
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <div class="flex flex-col gap-1">
              <label for="wg-local-address-input" class="text-xs font-semibold">{{ uiText('内网地址 (CIDR)', 'Local address (CIDR)') }}</label>
              <input
                v-model="draftWgLocalAddress"
                id="wg-local-address-input"
                data-testid="wg-local-address-input"
                placeholder="10.0.0.2/32, fd00::2/128"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="wg-public-key-input" class="text-xs font-semibold">{{ uiText('对端公钥 (Peer Public Key)', 'Peer public key') }}</label>
              <input
                v-model="draftWgPublicKey"
                id="wg-public-key-input"
                data-testid="wg-public-key-input"
                :placeholder="uiText('Base64 对端公钥', 'Base64 peer public key')"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="wg-private-key-input" class="text-xs font-semibold">{{ uiText('客户端私钥 (Private Key)', 'Client private key') }}</label>
              <input
                v-model="draftWgPrivateKey"
                :type="credentialType" autocomplete="new-password"
                id="wg-private-key-input"
                data-testid="wg-private-key-input"
                :placeholder="uiText('Base64 客户端私钥', 'Base64 client private key')"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="wg-psk-input" class="text-xs font-semibold">{{ uiText('预共享密钥 (可选)', 'Pre-shared key (optional)') }}</label>
              <input
                v-model="draftWgPreSharedKey"
                :type="credentialType" autocomplete="new-password"
                id="wg-psk-input"
                data-testid="wg-psk-input"
                :placeholder="uiText('Base64 预共享密钥', 'Base64 pre-shared key')"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="wg-mtu-input" class="text-xs font-semibold">{{ uiText('最大传输单元 (MTU)', 'Maximum transmission unit (MTU)') }}</label>
              <input
                v-model.number="draftWgMtu"
                id="wg-mtu-input"
                data-testid="wg-mtu-input"
                type="number"
                min="576"
                max="9000"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="wg-dns-input" class="text-xs font-semibold">{{ uiText('DNS 服务器', 'DNS servers') }}</label>
              <input
                v-model="draftWgDns"
                id="wg-dns-input"
                data-testid="wg-dns-input"
                placeholder="1.1.1.1, 8.8.8.8"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1 sm:col-span-2">
              <label for="wg-reserved-input" class="text-xs font-semibold">{{ uiText('保留字节 (可选，3 个 uint8)', 'Reserved bytes (optional, 3 uint8 values)') }}</label>
              <input
                v-model="draftWgReserved"
                id="wg-reserved-input"
                data-testid="wg-reserved-input"
                placeholder="0, 0, 0"
                class="input input-xs font-mono mt-1"
              />
            </div>
          </div>
        </div>

        <!-- TUIC Specific Fields -->
        <div v-else-if="node.protocol.toLowerCase() === 'tuic'" class="space-y-2.5 pt-2 border-t border-base-300">
          <div class="csp-section-title">
            {{ uiText('TUIC v5 连接与 QUIC 传输参数', 'TUIC v5 connection and QUIC transport parameters') }}
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <div class="flex flex-col gap-1">
              <label for="tuic-uuid-input" class="text-xs font-semibold">UUID</label>
              <input
                id="tuic-uuid-input"
                :type="credentialType" autocomplete="new-password"
                v-model="draftUuid"
                data-testid="tuic-uuid-input"
                placeholder="00000000-0000-4000-8000-000000000001"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="tuic-password-input" class="text-xs font-semibold">{{ uiText('认证密码', 'Authentication password') }}</label>
              <input
                v-model="draftPassword"
                id="tuic-password-input"
                :type="credentialType" autocomplete="new-password"
                data-testid="tuic-password-input"
                :placeholder="uiText('TUIC 认证密码', 'TUIC authentication password')"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="tuic-cc-select" class="text-xs font-semibold">{{ uiText('拥塞控制算法', 'Congestion control algorithm') }}</label>
              <select
                v-model="draftCongestionControl"
                id="tuic-cc-select"
                data-testid="tuic-cc-select"
                class="select select-xs font-mono mt-1"
              >
                <option value="">{{ uiText('（默认 / 未设置）', '(Default / not set)') }}</option>
                <option value="bbr">bbr</option>
                <option value="cubic">cubic</option>
                <option value="new_reno">new_reno</option>
              </select>
            </div>
            <div class="flex flex-col gap-1">
              <label for="tuic-udp-mode-select" class="text-xs font-semibold">{{ uiText('UDP 转发模式', 'UDP relay mode') }}</label>
              <select
                v-model="draftUdpRelayMode"
                id="tuic-udp-mode-select"
                data-testid="tuic-udp-mode-select"
                class="select select-xs font-mono mt-1"
              >
                <option value="">{{ uiText('（默认 / 未设置）', '(Default / not set)') }}</option>
                <option value="native">native</option>
                <option value="quic">quic</option>
              </select>
            </div>
            <div class="flex flex-col gap-1">
              <label for="tuic-alpn-input" class="text-xs font-semibold">{{ uiText('自定义 ALPN（可选），留空恢复默认', 'Custom ALPN (optional); leave blank to restore defaults') }}</label>
              <input
                id="tuic-alpn-input"
                v-model="draftAlpn"
                data-testid="tuic-alpn-input"
                placeholder="h3"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="tuic-sni-input" class="text-xs font-semibold">{{ uiText('自定义 SNI（可选），留空恢复默认', 'Custom SNI (optional); leave blank to restore defaults') }}</label>
              <input
                id="tuic-sni-input"
                v-model="draftSni"
                data-testid="tuic-sni-input"
                placeholder="tuic.example.com"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <label class="flex items-center gap-2 cursor-pointer sm:col-span-2 pt-1">
              <input
                v-model="draftDisableSni"
                data-testid="tuic-disable-sni-checkbox"
                type="checkbox"
                class="checkbox checkbox-primary checkbox-xs"
              />
              <span class="text-xs font-mono">{{ uiText('禁用 SNI (disable_sni)', 'Disable SNI (disable_sni)') }}</span>
            </label>
          </div>
        </div>

        <!-- Other Protocols (SS, VMess, VLESS, Trojan, Hysteria2) Plaintext Credential Fields -->
        <div v-else class="pt-2 border-t border-base-300 space-y-2.5">
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <div
              v-if="['vmess', 'vless'].includes(node.protocol.toLowerCase())"
              class="flex flex-col gap-1"
            >
              <label for="node-uuid-input" class="text-xs font-semibold">UUID</label>
              <input
                id="node-uuid-input"
                :type="credentialType" autocomplete="new-password"
                v-model="draftUuid"
                data-testid="node-uuid-input"
                placeholder="UUID"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div
              v-if="['ss', 'shadowsocks', 'vmess'].includes(node.protocol.toLowerCase())"
              class="flex flex-col gap-1"
            >
              <label for="node-method-input" class="text-xs font-semibold">{{ uiText('加密方式 (Cipher)', 'Cipher') }}</label>
              <input
                v-model="draftMethod"
                id="node-method-input"
                data-testid="node-method-input"
                placeholder="aes-256-gcm, chacha20-ietf-poly1305..."
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1 sm:col-span-2">
              <label for="node-password-input" class="text-xs font-semibold">{{ uiText('连接密码 / 密钥', 'Connection password / key') }}</label>
              <input
                v-model="draftPassword"
                id="node-password-input"
                :type="credentialType" autocomplete="new-password"
                data-testid="node-password-input"
                :placeholder="uiText('输入协议连接密码或密钥', 'Enter the protocol password or key')"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="node-sni-input" class="text-xs font-semibold">{{ uiText('自定义 SNI（可选），留空恢复默认', 'Custom SNI (optional); leave blank to restore defaults') }}</label>
              <input
                id="node-sni-input"
                v-model="draftSni"
                data-testid="node-sni-input"
                placeholder="sni.example.com"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <div class="flex flex-col gap-1">
              <label for="node-alpn-input" class="text-xs font-semibold">{{ uiText('自定义 ALPN（可选），留空恢复默认', 'Custom ALPN (optional); leave blank to restore defaults') }}</label>
              <input
                id="node-alpn-input"
                v-model="draftAlpn"
                data-testid="node-alpn-input"
                placeholder="h2, http/1.1"
                class="input input-xs font-mono mt-1"
              />
            </div>
            <label class="flex items-center gap-2 cursor-pointer sm:col-span-2 pt-1">
              <input
                v-model="draftDisableSni"
                data-testid="node-disable-sni-checkbox"
                type="checkbox"
                class="checkbox checkbox-primary checkbox-xs"
              />
              <span class="text-xs font-mono">{{ uiText('禁用 SNI (disable_sni)', 'Disable SNI (disable_sni)') }}</span>
            </label>
          </div>
        </div>

        <div class="flex items-center justify-between pt-2">
          <span
            v-if="connectionError"
            data-testid="node-connection-error"
            role="alert"
            class="text-error font-medium"
          >
            {{ displayText(connectionError) }}
          </span>
          <span
            v-else-if="connectionSaved"
            data-testid="node-connection-saved"
            role="status"
            class="text-success font-medium"
          >
            {{ uiText('连接参数已保存', 'Connection parameters saved') }}
          </span>
          <span v-else />
          <button
            type="submit"
            data-testid="node-save-connection-btn"
            class="btn btn-primary btn-sm"
            :disabled="savingConnection"
          >
            {{ t('common.save') }}
          </button>
        </div>
        </fieldset>
        <p v-else role="status">{{ uiText('正在加载连接参数…', 'Loading connection parameters…') }}</p>
      </form>

      <details ref="previewDetails" v-show="detailSection === 'export'" class="csp-section space-y-2" data-testid="node-preview-details">
        <summary class="font-semibold cursor-pointer">{{ uiText('已保存连接的导出预览', 'Export preview of the saved connection') }}</summary>
        <p data-testid="node-preview-scope-note" class="text-[11px] opacity-65">{{ uiText('本地片段仅展示已保存连接，不是完整编译输出；实际导出会应用客户端默认值。清空自定义 SNI 恢复默认，不会禁用 SNI 或证书校验。', 'This local snippet shows the saved connection, not the full compiled output; exports apply client defaults. Clearing custom SNI restores defaults without disabling SNI or certificate verification.') }}</p>
      <!-- Node Config Snippet Preview (Mihomo YAML / sing-box JSON) -->
      <div class="space-y-2">
        <div class="flex flex-wrap gap-2 items-center justify-between">
          <span class="font-bold text-xs">{{ uiText('节点导出格式预览', 'Node export format preview') }}</span>
          <div class="flex flex-wrap items-center gap-1">
            <button
              type="button"
              data-testid="node-preview-target-mihomo"
              :aria-pressed="previewTarget === 'mihomo'"
              class="btn btn-xs font-mono"
              :class="previewTarget === 'mihomo' ? 'btn-primary' : 'btn-ghost'"
              @click="previewTarget = 'mihomo'"
            >
              Mihomo (YAML)
            </button>
            <button
              type="button"
              data-testid="node-preview-target-singbox"
              :aria-pressed="previewTarget === 'singbox'"
              class="btn btn-xs font-mono"
              :class="previewTarget === 'singbox' ? 'btn-primary' : 'btn-ghost'"
              @click="previewTarget = 'singbox'"
            >
              sing-box (JSON)
            </button>
          </div>
        </div>
        <pre
          data-testid="node-config-preview"
          class="csp-code-preview"
        >{{ previewNodeSnippet }}</pre>
      </div>
      </details>
    </div>

    <template #footer>
      <div class="flex justify-end w-full">
        <button
          type="button"
          data-testid="node-drawer-close-btn"
          class="btn btn-ghost btn-sm"
          @click="requestClose"
        >
          {{ t('common.close') }}
        </button>
      </div>
    </template>
  </DrawerCard>
  <ConfirmModal
    :model-value="Boolean(discardAction)"
    :title="uiText('放弃未保存的连接修改？', 'Discard unsaved connection changes?')"
    :message="discardAction === 'reload' ? uiText('将使用当前最新详情替换草稿，未保存的修改将丢失。', 'Replace this draft with the latest details. Unsaved changes will be lost.') : uiText('关闭将丢弃当前连接草稿。保存失败的内容也不会保留。', 'Closing discards the connection draft, including edits from a failed save.')"
    :confirm-text="discardAction === 'reload' ? uiText('重载', 'Reload') : uiText('放弃并关闭', 'Discard and close')"
    tone="warning"
    data-testid="node-discard-draft-modal"
    @confirm="confirmDiscard"
    @update:model-value="!$event && (discardAction = null)"
  />
</template>

<style scoped>
.detail summary { padding-block: .75rem; font-size: .875rem; }
.detail .csp-tab { min-height: 2.5rem; flex-basis: 7rem; height: auto; flex-wrap: wrap; }
.detail :deep(.badge) { max-width: 100%; white-space: normal; }
.connection-editor :is(.input, .select) { min-width: 0; width: 100%; min-height: 2.25rem; font-size: .8125rem; }
.connection-editor .grid > * { min-width: 0; }
.check-row button { max-width: 12rem; padding-block: .375rem; }
</style>
