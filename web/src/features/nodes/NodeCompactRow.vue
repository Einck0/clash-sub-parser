<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { BoltIcon, ChevronDownIcon, EyeIcon, SignalIcon } from '@heroicons/vue/24/outline'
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
const busy = computed(() => props.manualActionBusy || props.probePending || props.probeState !== 'idle' || props.probeRunState === 'queued' || props.probeRunState === 'running')
const speedAction = computed(() => props.speedBusy ? uiText('测速中…', 'Measuring…') : uiText('手动带宽测速', 'Measure bandwidth'))
const expansionAction = computed(() => detailsExpanded.value ? uiText('收起', 'Collapse') : uiText('能力与端点', 'Capabilities & endpoint'))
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
    class="node-entry csp-ledger-row px-3 py-2.5 md:px-4 min-w-0 text-xs [overflow-wrap:anywhere]"
    :class="{ 'is-selected': selected }"
  >
    <div class="node-columns grid items-center gap-2.5 min-w-0">
      <div class="identity flex items-center gap-2 min-w-0">
        <label class="flex shrink-0 items-center justify-center min-h-9 w-7">
          <input type="checkbox" :checked="selected" :disabled="!selected && !eligibility.eligible" :title="unavailableReason" :data-testid="`node-checkbox-${node.logicalId}`" :aria-label="uiText(`选择 ${node.displayName}`, `Select ${node.displayName}`)" class="checkbox checkbox-primary checkbox-sm" @change="$emit('toggle-select', node.logicalId)" />
        </label>
        <div class="min-w-0 flex-1">
          <h3 class="font-medium text-sm leading-snug min-w-0">
            <button type="button" class="text-left w-full break-words [overflow-wrap:anywhere] hover:text-primary" @click="$emit('open-detail', node)">{{ node.displayName }}</button>
          </h3>
          <div class="flex flex-wrap items-center gap-x-2 mt-0.5 text-[var(--csp-text-muted)]">
            <span class="font-mono uppercase">{{ node.protocol }}</span>
            <span v-if="geoRegion" data-testid="node-geo-badge" class="font-medium">{{ geoRegion }}</span>
            <span v-else-if="node.capabilityDetails.geo" data-testid="node-geo-result" class="break-words">{{ uiText('地域', 'Geo') }}: {{ nodeCapabilityLabel(node, 'geo').label }}</span>
            <span v-if="!eligibility.eligible" data-testid="node-eligibility" class="min-w-0 text-warning" :title="unavailableReason" :aria-label="unavailableReason">{{ eligibility.reason === 'unconfirmed' ? uiText('检测资格待确认', 'Eligibility unconfirmed') : unavailableReason }}</span>
            <span v-else>{{ node.active ? t('common.enabled') : t('common.disabled') }}</span>
          </div>
        </div>
      </div>

      <div class="health min-w-0 space-y-1 tabular-nums">
        <div class="flex flex-wrap items-center gap-1.5" data-testid="node-primary-status">
          <StatusBadge data-testid="node-health-badge" :label="`${uiText('健康', 'Health')}: ${healthBadge.label}`" :tone="healthBadge.tone" />
          <StatusBadge data-testid="node-latency-badge" :label="`${uiText('延迟', 'Latency')}: ${resolveNodeLatencyMs(node) !== null ? formatNodeLatency(node) : '—'}`" :tone="nodeLatencyTone(node)" class="font-mono font-semibold" />
          <StatusBadge v-if="probePending" data-testid="node-probe-pending" :label="uiText('提交中', 'Submitting')" tone="warning" pulse />
        </div>
        <div class="text-[var(--csp-text-muted)]">
          <time v-if="node.lastProbedAt" :datetime="node.lastProbedAt" class="block" :title="uiText('连通性检测', 'Connectivity checked')">{{ new Date(node.lastProbedAt).toLocaleString() }}</time>
          <span v-if="probeState === 'idle' && diagnostic && diagnostic.code !== 'probe_missing'" data-testid="node-card-diagnostic-badge" class="break-words [overflow-wrap:anywhere]" :class="diagnostic.code === 'baseline_not_current' || diagnostic.code === 'baseline_unconfirmed' ? 'text-base-content/60' : 'text-warning'" :title="displayText(diagnostic.detail)">{{ diagnostic.shortLabel }}</span>
        </div>
        <p v-if="probeFeedback" role="alert" class="text-xs text-error break-words">{{ probeFeedback }}</p>
        <p v-if="resultRefreshFailed" role="status" class="text-xs text-warning">{{ uiText('检测结果读取失败，请刷新重试。', 'Could not read check results. Refresh to retry.') }}</p>
      </div>

      <div class="contents" data-testid="node-secondary-status">
        <NodeSpeedResult class="speed tabular-nums" :node="node" :busy="speedBusy" :failed="speedFailed" />
        <div class="risk min-w-0 space-y-1">
          <StatusBadge data-testid="node-risk-badge" :label="`${uiText('风险', 'Risk')}: ${riskBadge.label}`" :tone="riskBadge.tone" />
          <span class="block text-[var(--csp-text-muted)]" data-testid="node-risk-type">{{ uiText('出口', 'Exit type') }}: {{ nodeRiskTypeLabel(node) }}</span>
        </div>
      </div>
      <div class="commands flex flex-wrap items-center justify-end gap-1">
        <button type="button" data-testid="node-card-probe-btn" class="btn csp-btn-subtle btn-sm gap-1" :disabled="busy || !eligibility.eligible" :title="unavailableReason" @click="$emit('probe-node', node)">
          <BoltIcon class="size-4 text-primary" />
          {{ probePending ? uiText('提交中…', 'Submitting…') : uiText('普通检测', 'Probe') }}
        </button>
        <button type="button" data-testid="node-card-speed-btn" class="btn btn-ghost btn-sm" :disabled="busy || speedBusy || speedDisabled || !eligibility.eligible" :aria-label="speedAction" :title="unavailableReason || speedAction" @click="$emit('speed-node', node)">
          <SignalIcon class="size-4" />{{ speedBusy ? uiText('测速中', 'Measuring') : uiText('测速', 'Speed') }}
        </button>
        <button type="button" data-testid="node-inspect-btn" class="btn btn-ghost btn-sm btn-square" :title="t('nodes.inspectNode')" :aria-label="t('nodes.inspectNode')" @click="$emit('open-detail', node)"><EyeIcon class="size-4" /></button>
        <button type="button" data-testid="node-platform-details-toggle" class="btn btn-ghost btn-sm btn-square" :title="expansionAction" :aria-expanded="detailsExpanded" :aria-controls="`node-platform-details-${node.logicalId}`" @click="detailsExpanded = !detailsExpanded">
          <span class="sr-only">{{ expansionAction }}</span>
          <ChevronDownIcon class="size-4 transition-transform" :class="{ 'rotate-180': detailsExpanded }" />
        </button>
      </div>
    </div>

    <div v-if="detailsExpanded" :id="`node-platform-details-${node.logicalId}`" data-testid="node-platform-details-expanded" class="mt-3 py-3 border-t border-[var(--csp-border)] space-y-3 min-w-0">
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

<style scoped>
.node-entry { border-bottom: 1px solid var(--csp-border); }
.node-entry.is-selected {
  box-shadow: inset 3px 0 var(--color-primary);
  background: color-mix(in oklab, var(--color-primary) 7%, transparent);
}
.node-entry :deep(.badge) { max-width: 100%; white-space: normal; }
@media (max-width: 63.999rem) {
  .node-columns {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-areas: 'identity identity' 'health health' 'speed risk' 'commands commands';
  }
  .identity { grid-area: identity; }
  .health { grid-area: health; display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
  .speed { grid-area: speed; }
  .risk { grid-area: risk; }
  .commands { grid-area: commands; }
  .commands button { min-width: 2.5rem; min-height: 2.5rem; }
}
</style>
