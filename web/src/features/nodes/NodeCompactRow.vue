<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { BoltIcon, ChevronDownIcon } from '@heroicons/vue/24/outline'
import StatusBadge from '../../ui/StatusBadge.vue'
import NodeSpeedResult from './NodeSpeedResult.vue'
import NodeTargetCompatibility from './NodeTargetCompatibility.vue'
import { displayText } from '../../utils/displayNames'
import {
  formatExpandedPlatformLabel, formatNodeLatency, getNodeGeoRegion, getNodePlatformBadges,
  nodeCapabilityLabel, nodeHealthBadge, nodeHealthDiagnostic, nodeLatencyTone, nodeRiskBadge, nodeRiskTypeLabel,
  resolveNodeLatencyMs, nodeProbeEligibility, nodeProbeUnavailableReason, type NormalizedNode,
} from './nodeView'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'

const props = defineProps<{
  node: NormalizedNode
  selected: boolean
  probeState: 'probing' | 'queued' | 'idle'
  probePending?: boolean
  manualActionBusy?: boolean
  probeRunState?: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'expired'
  probeFeedback?: string
  resultRefreshPending?: boolean
  resultRefreshFailed?: boolean
  speedBusy?: boolean
  speedFailed?: boolean
  speedDisabled?: boolean
}>()

defineEmits<{
  (e: 'toggle-select', logicalId: string): void
  (e: 'open-detail', node: NormalizedNode): void
  (e: 'probe-node', node: NormalizedNode): void
  (e: 'speed-node', node: NormalizedNode): void
}>()
const detailsExpanded = ref(false)
watch(() => props.node.logicalId, () => { detailsExpanded.value = false })
const eligibility = computed(() => nodeProbeEligibility(props.node))
const unavailableReason = computed(() => nodeProbeUnavailableReason(props.node))
const healthBadge = computed(() => nodeHealthBadge(props.node))
const riskBadge = computed(() => nodeRiskBadge(props.node))
const diagnostic = computed(() => nodeHealthDiagnostic(props.node))
const geoRegion = computed(() => getNodeGeoRegion(props.node))
const streamingBadges = computed(() => getNodePlatformBadges(props.node, 'streaming'))
const aiBadges = computed(() => getNodePlatformBadges(props.node, 'ai'))
</script>

<template>
  <article
    data-testid="node-card"
    class="csp-node-row csp-ledger-row px-3 py-2.5 md:px-3.5 min-w-0"
    :class="{ 'bg-primary/6 ring-1 ring-inset ring-primary/35': selected }"
  >
    <div class="grid grid-cols-1 xl:grid-cols-[minmax(11rem,1.15fr)_minmax(14rem,1.45fr)_auto] items-center gap-2.5 text-xs min-w-0">
      <div class="flex items-start gap-2.5 min-w-0">
        <input type="checkbox" :checked="selected" :disabled="!selected && !eligibility.eligible" :title="unavailableReason" :data-testid="`node-checkbox-${node.logicalId}`" :aria-label="uiText(`选择 ${node.displayName}`, `Select ${node.displayName}`)" class="checkbox checkbox-primary checkbox-xs shrink-0 mt-0.5" @change="$emit('toggle-select', node.logicalId)" />
        <div class="min-w-0 flex-1">
          <h3 class="font-medium text-[13px] leading-snug min-w-0">
            <button type="button" class="text-left w-full break-words [overflow-wrap:anywhere] hover:text-primary" @click="$emit('open-detail', node)">{{ node.displayName }}</button>
          </h3>
          <div class="flex flex-wrap items-center gap-1.5 mt-0.5 text-[11px] text-base-content/60">
            <span class="font-mono uppercase px-1 py-px rounded bg-[var(--csp-surface-muted)] border border-[var(--csp-border)] text-[10px]">{{ node.protocol }}</span>
            <span v-if="geoRegion" data-testid="node-geo-badge" class="font-medium">{{ geoRegion }}</span>
            <span v-if="!eligibility.eligible" data-testid="node-eligibility" class="min-w-0 max-w-full truncate text-warning" :title="unavailableReason" :aria-label="unavailableReason">{{ eligibility.reason === 'unconfirmed' ? uiText('检测资格待确认', 'Eligibility unconfirmed') : unavailableReason }}</span>
            <span v-else>{{ node.active ? t('common.enabled') : t('common.disabled') }}</span>
          </div>
        </div>
      </div>

      <div class="min-w-0 flex-1 space-y-1">
        <div class="flex flex-wrap items-center gap-1.5" data-testid="node-primary-status">
          <StatusBadge data-testid="node-health-badge" :label="`${uiText('健康', 'Health')}: ${healthBadge.label}`" :tone="healthBadge.tone" />
          <StatusBadge data-testid="node-latency-badge" :label="`${uiText('延迟', 'Latency')}: ${resolveNodeLatencyMs(node) !== null ? formatNodeLatency(node) : '—'}`" :tone="nodeLatencyTone(node)" class="font-mono font-semibold" />
          <StatusBadge v-if="probePending" data-testid="node-probe-pending" :label="uiText('提交中', 'Submitting')" tone="warning" pulse />
        </div>
        <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[11px] text-base-content/65" data-testid="node-secondary-status">
          <NodeSpeedResult :node="node" :busy="speedBusy" :failed="speedFailed" />
          <StatusBadge data-testid="node-risk-badge" :label="`${uiText('风险', 'Risk')}: ${riskBadge.label}`" :tone="riskBadge.tone" />
          <span data-testid="node-risk-type">{{ uiText('出口', 'Exit type') }}: {{ nodeRiskTypeLabel(node) }}</span>
          <span v-if="node.lastProbedAt" class="text-[10.5px] text-base-content/55">{{ uiText('连通性检测', 'Connectivity checked') }} · {{ new Date(node.lastProbedAt).toLocaleString() }}</span>
          <span v-if="probeState === 'idle' && diagnostic && diagnostic.code !== 'probe_missing'" data-testid="node-card-diagnostic-badge" class="break-words [overflow-wrap:anywhere]" :class="diagnostic.code === 'baseline_not_current' || diagnostic.code === 'baseline_unconfirmed' ? 'text-base-content/60' : 'text-warning'" :title="displayText(diagnostic.detail)">{{ diagnostic.shortLabel }}</span>
        </div>
        <p v-if="probeFeedback" role="alert" class="text-xs text-error break-words">{{ probeFeedback }}</p>
        <p v-if="resultRefreshFailed" role="status" class="text-xs text-warning">{{ uiText('检测结果读取失败，请刷新重试。', 'Could not read check results. Refresh to retry.') }}</p>
      </div>

      <div class="flex flex-wrap items-center gap-1 md:justify-end shrink-0">
        <button type="button" data-testid="node-card-probe-btn" class="btn csp-btn-subtle btn-xs gap-1" :disabled="manualActionBusy || probePending || probeState !== 'idle' || probeRunState === 'queued' || probeRunState === 'running' || !eligibility.eligible" :title="unavailableReason" @click="$emit('probe-node', node)">
          <BoltIcon class="w-3 h-3 text-primary" />
          {{ probePending ? uiText('提交中…', 'Submitting…') : uiText('普通检测', 'Probe') }}
        </button>
        <button type="button" data-testid="node-card-speed-btn" class="btn btn-ghost btn-xs" :disabled="manualActionBusy || speedDisabled || probePending || probeState !== 'idle' || probeRunState === 'queued' || probeRunState === 'running' || !eligibility.eligible" :title="unavailableReason" @click="$emit('speed-node', node)">{{ speedBusy ? uiText('测速中…', 'Measuring…') : uiText('手动带宽测速', 'Measure bandwidth') }}</button>
        <button type="button" data-testid="node-inspect-btn" class="btn btn-ghost btn-xs" @click="$emit('open-detail', node)">{{ t('nodes.inspectNode') }}</button>
        <button type="button" data-testid="node-platform-details-toggle" class="btn btn-ghost btn-xs text-base-content/60" :aria-expanded="detailsExpanded" :aria-controls="`node-platform-details-${node.logicalId}`" @click="detailsExpanded = !detailsExpanded">
          {{ detailsExpanded ? uiText('收起', 'Collapse') : uiText('能力与端点', 'Capabilities & endpoint') }}
          <ChevronDownIcon class="w-3 h-3 transition-transform" :class="{ 'rotate-180': detailsExpanded }" />
        </button>
      </div>
    </div>

    <div v-if="detailsExpanded" :id="`node-platform-details-${node.logicalId}`" data-testid="node-platform-details-expanded" class="mt-2.5 p-2.5 rounded-md bg-[var(--csp-surface-muted)] border border-[var(--csp-border)] space-y-2.5 text-xs min-w-0">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-[11px] text-base-content/65">{{ uiText('平台能力详情（按最近一次检测证据）', 'Platform capability details from the latest probe evidence') }}</p>
        <p class="font-mono text-[11px] break-words [overflow-wrap:anywhere]">{{ node.connection.server }}<template v-if="node.connection.port">:{{ node.connection.port }}</template></p>
      </div>
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <section class="space-y-1.5">
          <h4 class="font-semibold text-[11px]">{{ t('nodes.streaming') }}</h4>
          <div class="flex flex-wrap gap-1.5">
            <StatusBadge v-for="badge in streamingBadges" :key="badge.platform" :label="formatExpandedPlatformLabel(badge)" :tone="badge.tone" :title="badge.tooltip" />
            <span v-if="node.capabilityDetails.streaming?.observed_at" class="text-[11px] text-base-content/60">{{ new Date(node.capabilityDetails.streaming.observed_at).toLocaleString() }}</span>
            <StatusBadge v-if="!streamingBadges.length" :label="nodeCapabilityLabel(node, 'streaming').label" :tone="nodeCapabilityLabel(node, 'streaming').tone" />
          </div>
        </section>
        <section class="space-y-1.5">
          <h4 class="font-semibold text-[11px]">{{ t('nodes.ai') }}</h4>
          <div class="flex flex-wrap gap-1.5">
            <StatusBadge v-for="badge in aiBadges" :key="badge.platform" :label="formatExpandedPlatformLabel(badge)" :tone="badge.tone" :title="badge.tooltip" />
            <span v-if="node.capabilityDetails.ai?.observed_at" class="text-[11px] text-base-content/60">{{ new Date(node.capabilityDetails.ai.observed_at).toLocaleString() }}</span>
            <StatusBadge v-if="!aiBadges.length" :label="nodeCapabilityLabel(node, 'ai').label" :tone="nodeCapabilityLabel(node, 'ai').tone" />
          </div>
        </section>
      </div>
      <NodeTargetCompatibility :node="node" />
    </div>
  </article>
</template>
