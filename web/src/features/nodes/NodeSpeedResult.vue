<script setup lang="ts">
import { computed } from 'vue'
import type { NormalizedNode } from './nodeView'
import { formatSpeed, probeFailureLabel, probeControlLabel } from '../probes/probeTypes'
import { uiText } from '../../locales/redesign'

const props = defineProps<{ node: NormalizedNode; busy?: boolean; failed?: boolean }>()
const speed = computed(() => props.node.capabilityDetails?.speed)
const validThroughput = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value) && value > 0
const sample = computed(() => {
  const latest = speed.value
  if ((latest?.verdict === 'available' || latest?.verdict === 'stale') && validThroughput(latest.throughput)) return latest
  return latest?.previous_speed && validThroughput(latest.previous_speed.throughput) ? latest.previous_speed : null
})
const current = computed(() => !props.busy && !props.failed && sample.value === speed.value && speed.value?.verdict === 'available' && !speed.value.stale)
const qualification = computed(() => {
  if (!sample.value) return ''
  const reason = sample.value.stale_reason
  const reasonLabel = reason === 'connection_revision_mismatch' ? uiText('连接已变化，显示之前采样', 'Connection changed; showing earlier sample')
    : reason === 'connection_revision_unknown' ? uiText('采样连接版本未确认', 'Sample connection revision unconfirmed')
    : reason === 'observation_time_invalid' ? uiText('采样时间异常', 'Invalid sample time')
    : reason === 'probe_marked_stale' ? uiText('检测标记为非当前记录', 'Probe marked this record as not current')
    : reason === 'latest_attempt_not_usable' ? uiText('显示此前可用采样', 'Showing the last usable sample')
    : speed.value?.stale || speed.value?.verdict === 'stale' ? uiText('之前采样，当前适用性未确认', 'Earlier sample; current applicability unconfirmed')
    : ''
  const attemptLabel = props.busy
    ? uiText('正在测速，保留上次采样', 'Measuring; previous sample retained')
    : props.failed
      ? uiText('本次测速未取得可用结果，保留上次采样', 'No usable result from this attempt; previous sample retained')
      : speed.value?.verdict === 'error' || sample.value !== speed.value
        ? probeFailureLabel(speed.value) || uiText('最近一次测速未取得可用结果', 'Latest attempt has no usable result')
        : ''
  return [reasonLabel, attemptLabel].filter(Boolean).join('；')
})
const label = computed(() => {
  if (sample.value) return formatSpeed(sample.value.throughput!)
  if (props.busy) return uiText('正在测速…', 'Measuring speed…')
  if (props.failed) return uiText('本次测速未取得可用结果', 'No usable result from this attempt')
  if (!speed.value) return uiText('尚未测速', 'Not measured')
  const failure = probeFailureLabel(speed.value) || probeControlLabel(speed.value)
  if (failure) return failure
  return uiText('测速结果不可用', 'Speed result unavailable')
})
const observedTime = computed(() => {
  const raw = sample.value?.observed_at
  if (!raw || !Number.isFinite(Date.parse(raw))) return ''
  return new Date(raw).toLocaleString()
})
</script>

<template>
  <div data-testid="node-speed-result" class="min-w-0 text-xs break-words [overflow-wrap:anywhere]" :class="current ? 'text-success' : 'text-base-content/70'">
    <span class="font-semibold">{{ uiText('带宽', 'Speed') }}: {{ label }}</span>
    <span v-if="qualification" data-testid="node-speed-qualification" class="ml-1">· {{ qualification }}</span>
    <span v-if="observedTime" class="block text-base-content/60">
      {{ uiText('采样时间', 'Observed') }}:
      <time :datetime="sample?.observed_at">{{ observedTime }}</time>
    </span>
  </div>
</template>
