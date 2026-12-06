<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales/redesign'
import { formatDigest, publicationStateLabel, targetLabel, type CompilerTarget, type PreviewResult, type PublicationDetail } from './publicationTypes'

const props = defineProps<{
  target: CompilerTarget
  preview: PreviewResult | null
  publication: PublicationDetail | null
  liveUrl: string
  exportMode: 'open' | 'protected' | null
}>()

const safeLiveAddress = computed(() => {
  if (!props.liveUrl) return ''
  try {
    const url = new URL(props.liveUrl, typeof window !== 'undefined' ? window.location.origin : 'http://localhost')
    return `${url.origin}${url.pathname}`
  } catch {
    return ''
  }
})

const includedCount = computed<number | null>(() => {
  const value = props.preview?.manifest?.node_count
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null
})

const frozenState = computed(() => {
  if (!props.publication) return uiText('尚未创建冻结发布', 'No frozen publication yet')
  return publicationStateLabel(props.publication.state, props.publication.revoked_at)
})

const canRevoke = computed(() => Boolean(props.publication && !props.publication.revoked_at && props.publication.state !== 'revoked'))
</script>

<template>
  <section class="csp-section space-y-4" data-testid="publication-delivery-summary" aria-labelledby="publication-delivery-summary-title">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h2 id="publication-delivery-summary-title" class="font-semibold">{{ uiText('交付摘要', 'Delivery summary') }}</h2>
        <p class="mt-1 text-xs text-base-content/70">{{ uiText('实时订阅与冻结发布分别记录，凭据只在明确的复制流程中出现。', 'Live refresh and frozen identity are tracked separately; credentials appear only in the deliberate copy flow.') }}</p>
      </div>
      <span class="badge badge-outline">{{ targetLabel(target) }}</span>
    </div>

    <dl class="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
      <div class="min-w-0">
        <dt class="text-xs text-base-content/65">{{ uiText('实时订阅', 'Live subscription') }}</dt>
        <dd v-if="safeLiveAddress" class="mt-1 break-all font-mono text-xs" data-testid="delivery-live-address">{{ safeLiveAddress }}</dd>
        <dd v-else class="mt-1 text-base-content/60" data-testid="delivery-live-unavailable">{{ uiText('不可用', 'Unavailable') }}</dd>
        <dd v-if="safeLiveAddress && exportMode === 'protected'" class="mt-1 text-xs text-warning" data-testid="delivery-live-protected">{{ uiText('受保护，凭据已隐藏', 'Protected; credential hidden') }}</dd>
      </div>
      <div>
        <dt class="text-xs text-base-content/65">{{ uiText('当前预览节点', 'Preview nodes') }}</dt>
        <dd v-if="includedCount !== null" class="mt-1 font-semibold" data-testid="delivery-included-count">{{ includedCount }}</dd>
        <dd v-else class="mt-1 text-base-content/60" data-testid="delivery-included-unknown">{{ uiText('未知', 'Unknown') }}</dd>
      </div>
      <div>
        <dt class="text-xs text-base-content/65">{{ uiText('快照摘要', 'Snapshot digest') }}</dt>
        <dd class="mt-1 break-all font-mono text-xs" data-testid="delivery-snapshot-digest">{{ publication ? formatDigest(publication.snapshot_digest) : '--' }}</dd>
      </div>
      <div>
        <dt class="text-xs text-base-content/65">{{ uiText('内容摘要', 'Content digest') }}</dt>
        <dd class="mt-1 break-all font-mono text-xs" data-testid="delivery-content-digest">{{ publication?.content_digest ? formatDigest(publication.content_digest) : '--' }}</dd>
      </div>
    </dl>

    <div class="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-base-300 pt-3 text-sm" data-testid="delivery-frozen-state">
      <span class="text-xs text-base-content/65">{{ uiText('冻结发布', 'Frozen publication') }}</span>
      <span :class="canRevoke ? 'badge badge-success badge-sm' : 'badge badge-neutral badge-sm'">{{ frozenState }}</span>
      <span v-if="canRevoke" class="text-xs text-base-content/70">{{ uiText('已保存，可撤销。', 'Stored and can be revoked.') }}</span>
      <span v-else-if="publication" class="text-xs text-base-content/70" data-testid="delivery-revoked-note">{{ uiText('已撤销，保留身份记录；不可再次撤销。', 'Revoked. Identity is retained for history and cannot be revoked again.') }}</span>
    </div>
  </section>
</template>
