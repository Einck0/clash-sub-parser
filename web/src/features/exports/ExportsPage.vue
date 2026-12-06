<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiField from '../../shared/ui/UiField.vue'
import UiConfirm from '../../shared/ui/UiConfirm.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import { targets } from './model'
import { useExports } from './useExports'
const { t, te } = useI18n()
const reason = (code: string) => te(`exportDesk.reasons.${code}`) ? t(`exportDesk.reasons.${code}`) : t('exportDesk.unknownReason')
const desk = useExports()
const { target, secret, preview, publication, previewBusy, mutation, actionFailure, diagnostics, manualCopy, copied, downloading, liveURL, frozenURL, busy, canPublish } = desk
const search = ref('')
const revokeOpen = ref(false)
const exclusions = computed(() => (preview.value?.manifest.excluded ?? []).filter(node => `${node.display_name} ${node.node_id} ${node.code}`.toLocaleLowerCase().includes(search.value.trim().toLocaleLowerCase())))
async function confirmRevoke() { await desk.revoke(); revokeOpen.value = false }
</script>
<template>
  <WorkspacePage :description="t('exports.intro')">
    <div class="export-target-bar"><label for="export-target">{{ t('exportDesk.target') }}</label><select id="export-target" v-model="target" :disabled="busy || mutation !== 'idle'"><option v-for="client in targets" :key="client.id" :value="client.id">{{ client.label }}</option></select><span>{{ t(target === 'mihomo' ? 'exports.full' : 'exports.nodesOnly') }}</span></div>
    <dl class="client-targets"><div v-for="client in targets" :key="client.id"><dt>{{ client.label }}</dt><dd>{{ t(client.id === 'mihomo' ? 'exports.full' : 'exports.nodesOnly') }}</dd><small v-if="client.id === 'mihomo'">{{ t('exports.mihomoAlias') }}</small></div></dl>
    <p class="boundary-note muted">{{ t('exports.boundaryNote') }}</p>
    <section class="export-section" aria-labelledby="live-title"><h2 id="live-title">{{ t('exportDesk.live') }}</h2><p class="muted">{{ t('exportDesk.liveNote') }}</p>
      <div class="delivery-settings"><div><h3>{{ t('exportDesk.access') }}</h3><QueryState :pending="desk.mode.isPending.value" :fetching="desk.mode.isFetching.value" :error="desk.mode.error.value" :has-data="desk.mode.data.value !== undefined" @retry="desk.mode.refetch()"><p>{{ t(desk.mode.data.value === 'open' ? 'exportDesk.open' : 'exportDesk.protected') }}</p></QueryState></div>
        <div><h3>{{ t('exportDesk.base') }}</h3><QueryState :pending="desk.base.isPending.value" :fetching="desk.base.isFetching.value" :error="desk.base.error.value" :has-data="desk.base.data.value !== undefined" @retry="desk.base.refetch()"><p class="wrap-anywhere">{{ desk.base.data.value || t('exportDesk.origin') }}</p><RouterLink to="/settings/connection">{{ t('nav.settings') }}</RouterLink></QueryState></div></div>
      <div v-if="desk.mode.data.value === 'protected'" class="export-secret"><UiField v-model="secret" type="password" autocomplete="off" :label="t('exportDesk.secret')" :disabled="!desk.deliveryReady.value" /><p class="muted">{{ t('exportDesk.secretHint') }}</p></div>
      <div class="form-actions"><UiButton variant="primary" :disabled="!liveURL" @click="desk.copy(liveURL)">{{ t('exportDesk.copyLive') }}</UiButton><UiButton :disabled="!liveURL" :busy="downloading" @click="desk.download('live')">{{ t('exportDesk.downloadLive') }}</UiButton></div>
    </section>
    <section class="export-section" aria-labelledby="snapshot-title"><div class="section-heading"><h2 id="snapshot-title">{{ t('exportDesk.snapshot') }}</h2><UiButton :disabled="busy || mutation !== 'idle'" :busy="previewBusy" @click="desk.refreshPreview()">{{ t(preview ? 'exportDesk.refresh' : 'exportDesk.preview') }}</UiButton></div><p class="muted">{{ t('exportDesk.snapshotNote') }}</p>
      <div v-if="preview" class="snapshot-result"><dl class="snapshot-summary"><div><dt>{{ t('exportDesk.included') }}</dt><dd>{{ preview.manifest.node_count }}</dd></div><div><dt>{{ t('exportDesk.excluded') }}</dt><dd>{{ preview.manifest.excluded_count }}</dd></div><div><dt>{{ t('exportDesk.snapshotId') }}</dt><dd>{{ preview.snapshot_id }}</dd></div><div><dt>{{ t('exportDesk.contentDigest') }}</dt><dd>{{ preview.content_digest }}</dd></div></dl>
        <div class="form-actions"><UiButton @click="desk.downloadPreview()">{{ t('exportDesk.downloadPreview') }}</UiButton><UiButton variant="primary" :disabled="!canPublish" :busy="mutation === 'publishing' || mutation === 'confirming'" @click="desk.publish()">{{ t('exportDesk.freeze') }}</UiButton></div>
        <details class="export-details"><summary>{{ t('exportDesk.content') }}</summary><pre tabindex="0" :aria-label="t('exportDesk.content')">{{ preview.content }}</pre></details>
        <details class="export-details" :open="preview.manifest.excluded_count > 0"><summary>{{ t('exportDesk.exclusions') }} · {{ preview.manifest.excluded_count }}</summary><UiField v-model="search" type="search" :label="t('exportDesk.search')" />
          <p v-if="!preview.manifest.excluded_count">{{ t('exportDesk.noExclusions') }}</p><p v-else-if="!exclusions.length">{{ t('exportDesk.noMatches') }}</p>
          <ul v-else class="exclusion-list"><li v-for="node in exclusions" :key="node.node_id"><strong>{{ node.display_name || node.node_id }}</strong><span>{{ reason(node.code) }} <code>{{ node.code }}</code></span></li></ul>
        </details>
      </div>
      <div v-if="diagnostics.length" class="diagnostic-list"><h3>{{ t('exportDesk.diagnostics') }}</h3><ul><li v-for="(diagnostic, index) in diagnostics" :key="`${diagnostic.code}-${index}`"><span>{{ reason(diagnostic.code) }}</span> <code>{{ diagnostic.code }}</code><span v-if="diagnostic.excluded_count !== undefined"> · {{ t('exportDesk.excluded') }} {{ diagnostic.excluded_count }}</span></li></ul></div>
    </section>
    <section v-if="publication" class="export-section" aria-labelledby="publication-title"><h2 id="publication-title">{{ t('exportDesk.publication') }}</h2><p role="status">{{ t(mutation === 'draft' ? 'exportDesk.draft' : mutation !== 'idle' ? 'exportDesk.pending' : publication.state === 'active' ? 'exportDesk.active' : 'exportDesk.revoked') }}</p><dl class="snapshot-summary"><div><dt>ID</dt><dd>{{ publication.id }}</dd></div><div><dt>{{ t('exportDesk.created') }}</dt><dd>{{ publication.created_at }}</dd></div></dl>
      <div class="form-actions"><UiButton :disabled="!frozenURL" @click="desk.copy(frozenURL)">{{ t('exportDesk.copyFrozen') }}</UiButton><UiButton :disabled="!frozenURL" :busy="downloading" @click="desk.download('frozen')">{{ t('exportDesk.downloadFrozen') }}</UiButton><UiButton :disabled="busy || mutation !== 'idle' || publication.state === 'revoked'" @click="revokeOpen = true">{{ t('exportDesk.revoke') }}</UiButton></div>
      <p v-if="publication.state === 'active' && mutation === 'idle' && desk.deliveryReady.value && !frozenURL" class="text-caution">{{ t('exportDesk.capabilityUnavailable') }}</p>
      <UiButton v-if="mutation === 'draft'" :busy="previewBusy" @click="desk.regenerateDraft()">{{ t('exportDesk.regenerateDraft') }}</UiButton>
      <UiButton v-if="publication.state === 'revoked' && mutation === 'idle'" @click="desk.newSnapshot()">{{ t('exportDesk.newSnapshot') }}</UiButton>
      <UiConfirm v-model:open="revokeOpen" :title="t('exportDesk.revokeTitle')" :description="t('exportDesk.revokeNote')" :confirm-label="t('exportDesk.confirmRevoke')" :busy="busy" @confirm="confirmRevoke" />
    </section>
    <section v-if="desk.retainedAttempts.value.length" class="export-section"><h2>{{ t('exportDesk.retainedAttempts') }}</h2><p class="muted">{{ t('exportDesk.retainedNote') }}</p><ul class="exclusion-list"><li v-for="attempt in desk.retainedAttempts.value" :key="attempt.publication.id"><span>{{ attempt.publication.id }}</span><UiButton :disabled="busy || mutation !== 'idle' || !!publication" @click="desk.inspectRetained(attempt.publication.id)">{{ t('exportDesk.inspectRetained') }}</UiButton></li></ul></section>
    <div class="delivery-feedback" aria-live="polite"><p v-if="actionFailure" role="alert">{{ t(`exportDesk.${actionFailure}`) }} <span v-if="desk.requestId.value">{{ t('common.requestId') }}: <code>{{ desk.requestId.value }}</code></span></p><UiButton v-if="mutation === 'unconfirmed' || mutation === 'draft'" :disabled="previewBusy" @click="desk.retryConfirmation()">{{ t('exportDesk.retryConfirmation') }}</UiButton><p v-if="copied" role="status">{{ t('exportDesk.copied') }}</p><label v-if="desk.deliveryReady.value && manualCopy" class="manual-copy">{{ t('exportDesk.manual') }}<textarea :value="manualCopy" readonly rows="3" @focus="($event.target as HTMLTextAreaElement).select()" /></label></div>
    <p class="muted">{{ t('exportDesk.sensitive') }}</p>
  </WorkspacePage>
</template>
<style scoped>
.export-target-bar{display:flex;align-items:center;gap:var(--space-3);flex-wrap:wrap;margin-bottom:var(--space-4)}
.export-target-bar label{font-weight:650}.export-target-bar select{width:auto;min-height:44px;padding:8px 12px;color:var(--ink);background:var(--surface);border:1px solid var(--control-line);border-radius:var(--radius-control)}
.export-section{padding-block:var(--space-6);border-top:1px solid var(--line)}.delivery-settings{display:grid;grid-template-columns:1fr 1fr;gap:var(--space-6)}
.export-secret{max-width:42rem}.snapshot-summary{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:var(--space-4);margin-block:var(--space-4)}.snapshot-summary dt{color:var(--ink-muted);font-size:.875rem}.snapshot-summary dd{margin:4px 0;overflow-wrap:anywhere;font-variant-numeric:tabular-nums}
.export-details{padding-block:var(--space-4);border-bottom:1px solid var(--line)}.export-details summary{cursor:pointer;min-height:44px;font-weight:600;display:list-item}.export-details pre{max-height:32rem;overflow:auto;white-space:pre;max-width:100%;padding:var(--space-4);background:var(--surface-muted);font-size:.8125rem}
.exclusion-list{padding:0;list-style:none;max-height:28rem;overflow:auto}.exclusion-list li{display:flex;justify-content:space-between;gap:var(--space-3);padding-block:var(--space-3);border-bottom:1px solid var(--line);overflow-wrap:anywhere}.diagnostic-list code{overflow-wrap:anywhere}.wrap-anywhere{overflow-wrap:anywhere}.manual-copy{display:grid;gap:var(--space-2)}.manual-copy textarea{width:100%;min-width:0;overflow-wrap:anywhere;padding:var(--space-3);color:var(--ink);background:var(--surface);border:1px solid var(--control-line);border-radius:var(--radius-control)}.delivery-feedback{min-height:2rem}
@media(max-width:767px){.delivery-settings{grid-template-columns:1fr;gap:var(--space-3)}.snapshot-summary{grid-template-columns:1fr}.exclusion-list li{display:grid}.export-target-bar select{flex:1}.export-target-bar span{flex-basis:100%}}
</style>
