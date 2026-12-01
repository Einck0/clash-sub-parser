<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales'
import type { ProbeObservation } from './probeTypes'
import { observationDNSEvidence } from './probeDnsEvidence'

const props = defineProps<{ observation: ProbeObservation }>()
const evidence = computed(() => observationDNSEvidence(props.observation))
</script>

<template>
  <section data-testid="observation-dns-evidence" class="rounded-lg border border-base-300 bg-base-100 p-3 text-xs space-y-3 min-w-0" :aria-label="uiText('本次观测 DNS 证据', 'DNS evidence for this observation')">
    <h3 class="font-semibold">{{ uiText('本次观测 DNS 证据', 'DNS evidence for this observation') }}</h3>
    <dl class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-2 min-w-0">
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('DNS 配置来源', 'DNS configuration source') }}</dt><dd data-testid="observation-dns-source" class="mt-0.5 break-words [overflow-wrap:anywhere]">{{ evidence.source }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('DNS 设置修订', 'DNS settings revision') }}</dt><dd data-testid="observation-dns-revision" class="mt-0.5 break-all font-mono">{{ evidence.revision }}</dd></div>
      <div class="min-w-0 sm:col-span-2"><dt class="text-base-content/60">{{ uiText('DNS 运行代际', 'DNS runtime generation') }}</dt><dd data-testid="observation-dns-generation" class="mt-0.5 break-all [overflow-wrap:anywhere] font-mono">{{ evidence.generation }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('节点地址 / 动态 ECH 来源', 'Node address / dynamic ECH source') }}</dt><dd data-testid="observation-dns-node-source" class="mt-0.5 break-words [overflow-wrap:anywhere]">{{ evidence.nodeSource }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('上游域名引导来源', 'Upstream hostname bootstrap source') }}</dt><dd data-testid="observation-dns-bootstrap-source" class="mt-0.5 break-words [overflow-wrap:anywhere]">{{ evidence.bootstrapSource }}</dd></div>
      <div class="min-w-0"><dt class="text-base-content/60">{{ uiText('降级原因', 'Fallback reason') }}</dt><dd class="mt-0.5">{{ uiText('当时未记录', 'Not recorded') }}</dd></div>
    </dl>
    <div class="space-y-2 min-w-0">
      <p data-testid="observation-dns-terminal" class="break-words [overflow-wrap:anywhere]"><span class="text-base-content/60">{{ uiText('终止归属', 'Terminal attribution') }}: </span>{{ evidence.terminal }}</p>
      <h4 class="font-medium">{{ uiText('观察到的解析器方法返回', 'Observed resolver method returns') }}</h4>
      <ul v-if="evidence.observed.rows.length" class="space-y-1">
        <li v-for="lookup in evidence.observed.rows" :key="lookup.key" data-testid="observation-dns-lookup" class="break-words [overflow-wrap:anywhere]">
          {{ lookup.stage }} · {{ lookup.method }} · {{ lookup.result }} · {{ uiText(`${lookup.count} 次`, `${lookup.count} returns`) }}
        </li>
      </ul>
      <p v-else data-testid="observation-dns-not-observed" class="text-base-content/65">{{ uiText('未记录解析器返回', 'No resolver returns recorded') }}</p>
      <p v-if="evidence.observed.unknown" data-testid="observation-dns-unknown-lookup" class="text-base-content/65">{{ uiText('含无法识别的观察记录（未展示原文）', 'Contains unknown observations (raw data not displayed)') }}</p>
    </div>
    <dl data-testid="observation-timing" class="flex flex-wrap gap-x-4 gap-y-2">
      <div v-if="evidence.elapsed !== null" data-testid="observation-elapsed"><dt class="text-base-content/60">{{ uiText('实际耗时', 'Actual elapsed time') }}</dt><dd>{{ evidence.elapsed }} ms</dd></div>
      <div v-if="evidence.timeout !== null" data-testid="observation-timeout"><dt class="text-base-content/60">{{ uiText('配置超时', 'Configured timeout') }}</dt><dd>{{ evidence.timeout }} ms</dd></div>
      <template v-if="evidence.legacyTime !== null">
        <div data-testid="observation-legacy-time"><dt class="text-base-content/60">{{ uiText('历史时间字段，用途未记录', 'Historical time field; purpose not recorded') }}</dt><dd>{{ evidence.legacyTime }} <span class="text-base-content/60">{{ uiText('（单位未记录）', '(unit not recorded)') }}</span></dd></div>
        <div data-testid="observation-timeout-unknown"><dt class="text-base-content/60">{{ uiText('配置超时', 'Configured timeout') }}</dt><dd>{{ uiText('当时未记录／未知', 'Not recorded / unknown') }}</dd></div>
      </template>
      <div v-else-if="evidence.elapsed === null && evidence.timeout === null" data-testid="observation-timing-unknown"><dt class="text-base-content/60">{{ uiText('实际耗时 / 配置超时', 'Actual elapsed time / configured timeout') }}</dt><dd>{{ uiText('当时未记录／未知', 'Not recorded / unknown') }}</dd></div>
    </dl>
    <p class="text-base-content/65 leading-relaxed">{{ uiText('配置来源不证明发生过解析。方法返回不等于线上 DNS 查询或节点连接成功；返回 ECH 配置数据也不代表核心已接受。', 'Configuration provenance does not prove a lookup ran. A method return is not a wire DNS query or node connection success; returned ECH configuration data does not prove core acceptance.') }}</p>
  </section>
</template>
