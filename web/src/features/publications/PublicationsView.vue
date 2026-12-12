<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ArrowDownTrayIcon, ClipboardDocumentCheckIcon, ClipboardDocumentIcon, CloudArrowUpIcon, EyeIcon, EyeSlashIcon } from '@heroicons/vue/24/outline'
import ModalDialog from '../../ui/ModalDialog.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import PageToolbar from '../../ui/PageToolbar.vue'
import { fetchAuthSettings } from '../auth/authSettings'
import { ApiError } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'
import { COMPILER_TARGETS, type CompilerTarget, type ExcludedNode, targetLabel } from './publicationTypes'
import { publicationSession, usePublications } from './usePublications'

const {
  selectedTarget, preview, activePublication, loadingPreview, publishing, revoking,
  error, errorDetail, preflightDiagnostics, fetchPreview, publish, revoke,
  downloadFile, getFullExportUrl, copyToClipboard, getDirectUrl, copyDirectUrl,
  copiedTarget, manualCopyUrl, manualCopyModalOpen,
} = usePublications()
const exportWorkspace = ref<'live' | 'snapshot'>('live')
const selectedClient = computed(() => COMPILER_TARGETS.find(item => item.target === selectedTarget.value) ?? COMPILER_TARGETS[0]!)
const exportMode = ref<'open' | 'protected' | null>(null)
const exportModeError = ref('')
const loadingExportMode = ref(false)
const exportModeSession = ref(-1)
const linkVisible = ref(false)
const frozenLinkVisible = ref(false)
const exclusionSearch = ref('')
const exclusionLimit = ref(50)
watch([exclusionSearch, preview], () => { exclusionLimit.value = 50 })
const revokeOpen = ref(false)
const revokeError = ref('')
const generatedAt = ref('')
let outputGeneration = 0
watch([exportWorkspace, selectedTarget, publicationSession, () => activePublication.value?.id], () => {
  ++outputGeneration
  linkVisible.value = false
  frozenLinkVisible.value = false
  revokeOpen.value = false
  revokeError.value = ''
  manualCopyModalOpen.value = false
  manualCopyUrl.value = ''
}, { flush: 'sync' })
watch([selectedTarget, publicationSession], () => {
  generatedAt.value = ''
  exclusionSearch.value = ''
}, { flush: 'sync' })
const liveUrls = computed(() => {
  const confirmed = !loadingExportMode.value && exportModeSession.value === publicationSession.value
  return Object.fromEntries(COMPILER_TARGETS.map(item => [item.target,
    confirmed && exportMode.value ? getDirectUrl(item.target, { mode: exportMode.value }) : '',
  ])) as Record<CompilerTarget, string>
})
async function loadExportMode() {
  if (loadingExportMode.value) return
  loadingExportMode.value = true
  exportModeError.value = ''
  const session = publicationSession.value
  try {
    const settings = await fetchAuthSettings()
    if (!settings || !['open', 'protected'].includes(settings.export_mode)) throw new Error(uiText('无法确认订阅访问模式', 'Unable to confirm export access mode'))
    if (session === publicationSession.value) {
      exportMode.value = settings.export_mode
      exportModeSession.value = session
    }
  } catch (err) {
    if (session === publicationSession.value) {
      exportMode.value = null
      exportModeError.value = displayText(err instanceof Error ? err.message : uiText('读取订阅访问模式失败', 'Failed to read export access mode'))
    }
  } finally { loadingExportMode.value = false }
}
onMounted(() => { void loadExportMode() })
function exclusionLabel(item: ExcludedNode): string {
  const id = /^[a-zA-Z0-9_-]{1,128}$/.test(item.node_id) ? item.node_id : ''
  const fallback = id.length > 24 ? `${id.slice(0,12)}…${id.slice(-6)}` : id
  return displayName(item.display_name, fallback || uiText('名称不可用', 'Name unavailable'), item.node_id)
}
const filteredExclusions = computed(() => {
  const q = exclusionSearch.value.trim().toLowerCase()
  return (preview.value?.manifest?.excluded || []).filter(item =>
    !q || `${exclusionLabel(item)} ${item.code || ''} ${item.reason || ''}`.toLowerCase().includes(q))
})
const ready = computed(() => Boolean(!loadingPreview.value && !error.value &&
  preview.value?.target === selectedTarget.value && preview.value?.snapshot_id && preview.value?.manifest))
async function handlePreview(target: CompilerTarget) {
  exportWorkspace.value = 'snapshot'
  selectedTarget.value = target
  exclusionSearch.value = ''
  const result = await fetchPreview(target)
  if (result && preview.value?.snapshot_id === result.snapshot_id && selectedTarget.value === target) generatedAt.value = new Date().toLocaleTimeString()
}
async function handlePublish() {
  if (!ready.value || publishing.value || revoking.value || !preview.value?.snapshot_id) return
  const target = selectedTarget.value
  const snapshot = preview.value.snapshot_id
  const session = publicationSession.value
  try {
    await publish(target, snapshot)
    if (selectedTarget.value === target && publicationSession.value === session) toastStore.push({ message: uiText('已按当前预览创建冻结发布', 'Frozen publication created from this preview'), tone: 'success' })
  } catch { /* The persistent error region contains the server diagnostics. */ }
}
function handlePreviewDownload() {
  if (!ready.value || !preview.value) return
  try {
    downloadFile(preview.value.filename, preview.value.content, preview.value.content_type)
    toastStore.push({ message: uiText('已开始下载当前预览', 'Download started for this preview'), tone: 'success' })
  } catch (err) {
    toastStore.push({ message: displayText(err instanceof Error ? err.message : uiText('下载失败，请重试', 'Download failed; retry')), tone: 'error' })
  }
}
async function handleCopyPublication() {
  const generation = outputGeneration
  const url = getFullExportUrl()
  if (!url) return
  const target = selectedTarget.value
  const session = publicationSession.value
  const copied = await copyToClipboard(url)
  if (generation !== outputGeneration || target !== selectedTarget.value || session !== publicationSession.value || url !== getFullExportUrl()) return
  if (copied) toastStore.push({ message: uiText('已复制冻结发布链接', 'Frozen publication link copied'), tone: 'success' })
  else { manualCopyUrl.value = url; manualCopyModalOpen.value = true }
}
async function handleCopy(target: CompilerTarget) {
  if (!exportMode.value || !liveUrls.value[target]) return
  if ((await copyDirectUrl(target, { mode: exportMode.value })).copied) toastStore.push({ message: t('publications.copyExportUrl'), tone: 'success' })
}
async function handleRevoke() {
  if (!activePublication.value || revoking.value) return
  const generation = outputGeneration
  try { await revoke(activePublication.value.id); revokeOpen.value = false; revokeError.value = '' }
  catch (err) {
    if (generation === outputGeneration) revokeError.value = displayText(err instanceof Error ? err.message : uiText('撤销失败，请重试', 'Revocation failed; retry'))
  }
}
</script>

<template>
  <section class="csp-workspace space-y-5 [overflow-wrap:anywhere]" data-testid="client-subscriptions-page">
    <PageToolbar :title="t('publications.title')" />

    <div class="publication-workbench csp-data-surface">
      <aside class="publication-client space-y-5" :aria-label="uiText('客户端与输出范围', 'Client and output scope')">
        <label class="block space-y-2">
          <span class="font-medium">{{ uiText('客户端', 'Client') }}</span>
          <select v-model="selectedTarget" :disabled="publishing || revoking" class="select select-sm w-full" :aria-label="t('publications.selectTarget')" data-testid="preview-target-select">
            <option v-for="item in COMPILER_TARGETS" :key="item.target" :value="item.target">{{ item.label }}</option>
          </select>
        </label>
        <div class="space-y-2" data-testid="client-output-scope">
          <h3 class="font-medium">{{ uiText('输出范围', 'Output scope') }}</h3>
          <p class="text-sm text-base-content/65">{{ selectedTarget === 'mihomo' ? uiText('节点、策略组与分流规则', 'Nodes, policy groups and routing rules') : uiText('仅节点，不包含策略组和分流规则', 'Nodes only. Policy groups and routing rules are not included.') }}</p>
          <span class="badge badge-sm badge-ghost font-mono">.{{ selectedClient.ext }}</span>
        </div>
        <details class="text-xs text-base-content/65">
          <summary class="cursor-pointer font-medium">{{ uiText('支持的节点协议', 'Supported node protocols') }}</summary>
          <p class="mt-2 break-words leading-relaxed">{{ selectedClient.protocols.join(' · ') }}</p>
        </details>
      </aside>

      <div class="publication-output min-w-0">
        <nav class="csp-tabs mb-5" :aria-label="uiText('输出方式', 'Output method')">
          <button type="button" class="csp-tab" :class="{ 'csp-tab-active': exportWorkspace === 'live' }" :aria-pressed="exportWorkspace === 'live'" aria-controls="publication-live" data-testid="export-live-tab" @click="exportWorkspace = 'live'">{{ uiText('实时订阅', 'Live subscription') }}</button>
          <button type="button" class="csp-tab" :class="{ 'csp-tab-active': exportWorkspace === 'snapshot' }" :aria-pressed="exportWorkspace === 'snapshot'" aria-controls="publication-snapshot" data-testid="export-snapshot-tab" @click="exportWorkspace = 'snapshot'">{{ uiText('下载与冻结链接', 'Download & frozen link') }}</button>
        </nav>

        <section v-show="exportWorkspace === 'live'" id="publication-live" class="space-y-5" data-testid="export-live-panel">
          <div :data-testid="`client-subscription-row-${selectedTarget}`" class="min-w-0 space-y-4">
            <header>
              <h2 class="csp-section-title">{{ selectedClient.label }}</h2>
              <p class="mt-1 text-sm text-base-content/65">{{ uiText('客户端刷新时获取最新已保存配置。', 'Client refreshes use the latest saved configuration.') }}</p>
            </header>
            <div class="space-y-2">
              <div class="flex flex-wrap items-center gap-2">
                <label :for="`live-url-${selectedTarget}`" class="text-xs font-medium">{{ uiText('订阅地址', 'Subscription URL') }}</label>
                <span v-if="exportMode" class="badge badge-sm badge-ghost">{{ exportMode === 'protected' ? uiText('凭据保护', 'Protected') : uiText('公开访问', 'Open access') }}</span>
              </div>
              <div class="publication-url-row">
                <input :id="`live-url-${selectedTarget}`" readonly :type="exportMode === 'protected' && !linkVisible ? 'password' : 'text'" :value="liveUrls[selectedTarget]" :data-testid="`direct-url-input-${selectedTarget}`" class="input input-sm w-full font-mono text-xs min-w-0" :aria-label="`${selectedClient.label} ${uiText('实时订阅地址', 'live subscription URL')}`" />
                <button v-if="exportMode === 'protected' && liveUrls[selectedTarget]" type="button" class="btn btn-ghost btn-sm btn-square" :aria-label="linkVisible ? uiText('隐藏订阅凭据', 'Hide subscription credentials') : uiText('显示订阅凭据', 'Show subscription credentials')" :title="linkVisible ? uiText('隐藏订阅凭据', 'Hide subscription credentials') : uiText('显示订阅凭据', 'Show subscription credentials')" :aria-pressed="linkVisible" data-testid="reveal-live-url" @click="linkVisible = !linkVisible"><EyeSlashIcon v-if="linkVisible" class="size-4" /><EyeIcon v-else class="size-4" /></button>
              </div>
              <p v-if="exportMode === 'protected'" class="text-xs text-warning" data-testid="live-credential-warning">{{ uiText('链接包含管理凭据，请勿公开或转发给不信任的人。', 'This link contains admin credentials. Do not share it publicly or with untrusted people.') }}</p>
            </div>
            <div class="flex flex-wrap gap-2">
              <button type="button" class="btn btn-primary btn-sm gap-2" :disabled="!liveUrls[selectedTarget]" data-testid="copy-client-subscription-btn" :data-testid-target="`copy-client-subscription-${selectedTarget}`" :data-target="selectedTarget" @click="handleCopy(selectedTarget)">
                <ClipboardDocumentCheckIcon v-if="copiedTarget === selectedTarget" class="size-4" /><ClipboardDocumentIcon v-else class="size-4" />
                {{ copiedTarget === selectedTarget ? t('common.copied') : uiText('复制实时链接', 'Copy live link') }}
              </button>
              <a href="#/subscriptions" class="btn btn-ghost btn-sm" data-testid="update-subscription-sources">{{ uiText('更新订阅来源', 'Update subscription sources') }}</a>
            </div>
          </div>
          <p v-if="loadingExportMode" role="status" class="text-sm text-base-content/60">{{ uiText('正在确认订阅访问模式…', 'Checking subscription access mode…') }}</p>
          <div v-else-if="!liveUrls[selectedTarget]" class="csp-control-surface space-y-2" data-testid="live-link-unavailable" role="alert">
            <p class="text-sm">{{ exportModeError || uiText('订阅链接不可用，请重新登录后重试。', 'Subscription URL unavailable. Sign in again and retry.') }}</p>
            <button class="btn btn-sm csp-btn-subtle" @click="loadExportMode">{{ t('common.retry') }}</button>
          </div>
        </section>

        <section v-show="exportWorkspace === 'snapshot'" id="publication-snapshot" class="space-y-5" data-testid="publication-preview-panel">
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
              <h2 class="csp-section-title">{{ uiText('冻结当前配置', 'Freeze current configuration') }}</h2>
              <p class="mt-1 text-sm text-base-content/65">{{ uiText('内容不会随订阅更新；预览后可下载或创建独立链接。', 'Contents do not change with subscription updates. Preview to download or create a separate link.') }}</p>
            </div>
            <button v-if="exportWorkspace === 'snapshot'" type="button" class="btn btn-primary btn-sm gap-2" :disabled="loadingPreview || publishing" data-testid="generate-preview-btn" @click="handlePreview(selectedTarget)">
              <span v-if="loadingPreview" class="loading loading-spinner loading-xs" /><EyeIcon v-else class="size-4" />
              {{ loadingPreview ? uiText('生成预览中…', 'Generating preview…') : uiText('生成 / 刷新预览', 'Generate / refresh preview') }}
            </button>
          </header>
          <div v-if="error" class="csp-control-surface space-y-2 text-error" role="alert" data-testid="preview-error">
            <p class="text-sm break-words">{{ displayText(error) }}</p>
            <p v-if="errorDetail instanceof ApiError" class="text-xs">HTTP {{ errorDetail.status }} · {{ errorDetail.code }}</p>
            <p v-for="(diag, index) in preflightDiagnostics" :key="index" class="text-xs break-words">{{ displayText(diag.message) }}</p>
            <details v-if="errorDetail instanceof ApiError && errorDetail.requestId" class="text-xs text-base-content/60">
              <summary class="cursor-pointer">{{ uiText('故障排查编号', 'Troubleshooting reference') }}</summary><span data-testid="preview-error-request-id">{{ errorDetail.requestId }}</span>
            </details>
          </div>
          <div v-if="ready && preview?.manifest" class="space-y-5">
            <div class="csp-control-surface flex flex-wrap items-center gap-x-5 gap-y-2 text-sm" data-testid="preview-context">
              <span>{{ targetLabel(preview.target) }}</span><strong>{{ uiText('可导出', 'Exportable') }} {{ preview.manifest.node_count }}</strong>
              <span class="text-base-content/65">{{ uiText('排除', 'Excluded') }} {{ preview.manifest.excluded_count }}</span>
              <span class="ml-auto text-xs text-base-content/55">{{ generatedAt }}</span>
            </div>
            <p v-for="(diag, index) in preflightDiagnostics" :key="index" class="text-xs text-warning break-words">{{ displayText(diag.message) }}</p>
            <details v-if="preview.manifest.excluded?.length" open data-testid="preview-exclusions" class="space-y-3">
              <summary class="cursor-pointer font-medium">{{ uiText('排除节点与原因', 'Excluded nodes and reasons') }} · {{ preview.manifest.excluded.length }}</summary>
              <input v-model="exclusionSearch" type="search" class="input input-sm w-full" :aria-label="uiText('查找排除节点或原因', 'Find excluded node or reason')" :placeholder="uiText('查找节点名称、原因…', 'Find node or reason…')" data-testid="exclusion-search" />
              <ul class="max-h-64 overflow-y-auto divide-y divide-base-content/10 text-sm">
                <li v-for="(item, index) in filteredExclusions.slice(0, exclusionLimit)" :key="item.node_id + ':' + index" class="py-2 space-y-1"><p class="font-medium break-words">{{ exclusionLabel(item) }}</p><p class="text-xs text-base-content/60 break-words">{{ displayText(item.reason || item.code || '') }}</p></li>
              </ul>
              <p v-if="!filteredExclusions.length" class="text-xs text-base-content/60">{{ uiText('没有匹配的排除节点', 'No matching excluded nodes') }}</p>
              <button v-if="filteredExclusions.length > exclusionLimit" type="button" class="btn btn-sm btn-ghost" data-testid="exclusions-show-more" @click="exclusionLimit += 50">{{ uiText('显示更多', 'Show more') }} {{ exclusionLimit }} / {{ filteredExclusions.length }}</button>
            </details>
            <details class="space-y-2" data-testid="preview-content-details">
              <summary class="cursor-pointer text-sm font-medium">{{ uiText('配置内容（可能包含敏感凭据）', 'Configuration content (may contain credentials)') }}</summary>
              <pre class="csp-code-preview max-h-96 overflow-auto text-xs" data-testid="preview-content">{{ preview.content }}</pre>
            </details>
            <div class="flex flex-wrap gap-2" data-testid="preview-actions">
              <button type="button" class="btn btn-sm csp-btn-subtle gap-2" :disabled="publishing" data-testid="download-preview-btn" @click="handlePreviewDownload"><ArrowDownTrayIcon class="size-4" />{{ uiText('下载当前预览', 'Download preview') }}</button>
              <button type="button" class="btn btn-sm btn-primary gap-2" :disabled="publishing || revoking" data-testid="publish-preview-btn" @click="handlePublish"><span v-if="publishing" class="loading loading-spinner loading-xs" /><CloudArrowUpIcon v-else class="size-4" />{{ uiText('创建冻结链接', 'Create frozen link') }}</button>
            </div>
          </div>
          <p v-else-if="!error" class="py-6 text-sm text-base-content/55" role="status">{{ loadingPreview ? uiText('正在检查当前配置…', 'Checking current configuration…') : uiText('尚未生成预览', 'No preview generated') }}</p>
          <section v-if="activePublication && !activePublication.revoked_at && activePublication.state !== 'revoked'" class="publication-frozen space-y-3" data-testid="frozen-publication-result">
            <h3 class="font-medium">{{ uiText('已创建的冻结链接', 'Created frozen link') }}</h3>
            <p class="text-xs text-base-content/65">{{ targetLabel(activePublication.target) }} · {{ uiText('内容固定，不随实时订阅变更', 'Fixed contents, independent of the live subscription') }}</p>
            <div class="publication-url-row">
              <input readonly :type="frozenLinkVisible ? 'text' : 'password'" :value="getFullExportUrl()" class="input input-sm w-full font-mono text-xs min-w-0" :aria-label="uiText('冻结发布地址', 'Frozen publication URL')" data-testid="frozen-publication-url" />
              <button v-if="getFullExportUrl()" type="button" class="btn btn-ghost btn-sm btn-square" :aria-label="frozenLinkVisible ? uiText('隐藏冻结链接', 'Hide frozen link') : uiText('显示冻结链接', 'Show frozen link')" :title="frozenLinkVisible ? uiText('隐藏冻结链接', 'Hide frozen link') : uiText('显示冻结链接', 'Show frozen link')" :aria-pressed="frozenLinkVisible" data-testid="reveal-frozen-url" @click="frozenLinkVisible = !frozenLinkVisible"><EyeSlashIcon v-if="frozenLinkVisible" class="size-4" /><EyeIcon v-else class="size-4" /></button>
            </div>
            <p v-if="!getFullExportUrl()" class="text-xs text-warning">{{ uiText('此冻结链接的访问凭据不可用，请重新创建。', 'Access credentials for this frozen link are unavailable. Create a new one.') }}</p>
            <div class="flex flex-wrap gap-2">
              <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="!getFullExportUrl()" data-testid="copy-frozen-publication-btn" @click="handleCopyPublication">{{ uiText('复制冻结链接', 'Copy frozen link') }}</button>
              <button type="button" class="btn btn-ghost btn-sm text-error" :disabled="revoking || publishing" data-testid="revoke-frozen-publication-btn" @click="revokeError = ''; revokeOpen = true">{{ uiText('撤销冻结链接', 'Revoke frozen link') }}</button>
            </div>
          </section>
        </section>
      </div>
    </div>
    <ConfirmModal v-model="revokeOpen" :title="uiText('撤销冻结发布？', 'Revoke frozen publication?')" :message="revokeError || uiText('此冻结链接将立即失效，实时订阅不受影响。', 'This frozen link will stop working immediately. Live subscriptions are unaffected.')" :confirm-text="uiText('撤销链接', 'Revoke link')" :loading="revoking" tone="danger" @confirm="handleRevoke" @cancel="revokeOpen = false" />
    <ModalDialog v-model="manualCopyModalOpen" :title="t('publications.manualCopyTitle')">
      <p class="text-sm text-base-content/70 mb-3">{{ t('publications.manualCopyDesc') }}</p>
      <textarea readonly rows="3" :value="manualCopyUrl" :aria-label="uiText('订阅链接', 'Subscription URL')" data-testid="manual-copy-textarea" class="textarea w-full font-mono text-xs select-all bg-base-200" @focus="($event.target as HTMLTextAreaElement).select()" />
      <template #footer><button class="btn btn-primary btn-sm" @click="manualCopyModalOpen = false">{{ uiText('完成', 'Done') }}</button></template>
    </ModalDialog>
  </section>
</template>

<style scoped>
.publication-workbench { display: grid; grid-template-columns: minmax(0, 1fr); overflow: hidden; }
.publication-client { padding: 1.25rem; background: color-mix(in srgb, var(--csp-surface-tint, currentColor) 5%, transparent); border-bottom: 1px solid color-mix(in srgb, currentColor 10%, transparent); }
.publication-output { padding: 1.25rem; }
.publication-url-row { display: flex; align-items: center; gap: .5rem; min-width: 0; }
.publication-url-row input { flex: 1 1 0; }
.publication-frozen { padding-top: 1.25rem; border-top: 1px solid color-mix(in srgb, currentColor 12%, transparent); }
@media (min-width: 1024px) {
  .publication-workbench { grid-template-columns: 16rem minmax(0, 1fr); }
  .publication-client { border-bottom: 0; border-right: 1px solid color-mix(in srgb, currentColor 10%, transparent); }
}
</style>
