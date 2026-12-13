<script setup lang="ts">
import { computed } from 'vue'
import Drawer from '../../ui/Drawer.vue'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'
import ChainEndpoint from './ChainEndpoint.vue'
import type { UseChainDraftReturn } from './useChainDraft'
import type { OptionsResult, ProxyChainTargetType } from './types'

const props = defineProps<{
  draftManager: UseChainDraftReturn
  options: OptionsResult
  optionsVerified: boolean
  optionsLoading: boolean
  recoveryError: string
  recovering: boolean
}>()
defineEmits<{ close: []; reload: []; rebase: []; 'retry-options': [] }>()
const {
  isOpen, isEditing, saving, saveError, conflictState, draft, isDirty, previewLoading, previewError,
  previewEffects, isPreviewStale, setTargetType, setDialerType, setTargetId, setDialerId, setEnabled,
  setSortOrder, setNote, triggerPreview, save,
} = props.draftManager
const busy = computed(() => saving.value || props.recovering)
function candidates(type: ProxyChainTargetType) {
  if (type === 'subscription') return props.options.subscriptions
  return type === 'node_group' ? props.options.groups : props.options.nodes
}
const targets = computed(() => candidates(draft.value.target_type))
const dialers = computed(() => candidates(draft.value.dialer_type))
const missing = computed(() => props.optionsVerified && (
  (draft.value.target_id && !targets.value.some(item => item.id === draft.value.target_id)) ||
  (draft.value.dialer_id && !dialers.value.some(item => item.id === draft.value.dialer_id))
))
// The preview endpoint resolves the entire configuration, not only this binding.
const effect = computed(() => previewEffects.value.find(item => item.binding_id === (draft.value.id || 'preview-temp-binding')))
const stats = computed(() => [
  [uiText('覆盖目标', 'Targets'), effect.value?.target_count],
  [uiText('生效', 'Winning'), effect.value?.chain_count],
  [uiText('跳过', 'Skipped'), effect.value?.skip_count],
  [uiText('被覆盖', 'Overridden'), effect.value?.overridden_count],
] as const)
function changeDialer(type: ProxyChainTargetType) {
  if (type !== 'subscription') setDialerType(type)
}
</script>

<template>
  <Drawer :model-value="isOpen" :title="isEditing ? uiText('编辑链式代理绑定', 'Edit binding') : uiText('新建链式代理绑定', 'New binding')" @update:model-value="(show: boolean) => { if (!show && !busy) $emit('close') }">
    <div data-testid="chain-drawer" class="space-y-5 min-w-0 text-sm [overflow-wrap:anywhere]">
      <div v-if="!optionsVerified" class="flex flex-wrap items-center gap-2" data-testid="chain-options-unverified" role="status">
        <span>{{ uiText('候选待确认，名称可能来自缓存。', 'Options unverified; names may be cached.') }}</span>
        <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="optionsLoading || busy" @click="$emit('retry-options')">{{ uiText('重试候选读取', 'Retry options') }}</button>
      </div>
      <p v-else-if="missing" class="text-warning" role="status" data-testid="chain-missing-notice">{{ uiText('存在失效引用，可更换目标或跳板，也可停用绑定。', 'Missing reference. Replace the target or dialer, or disable this binding.') }}</p>
      <fieldset :disabled="busy" class="grid gap-5 min-w-0">
        <ChainEndpoint side="target" :type="draft.target_type" :selected="draft.target_id" :items="targets" :verified="optionsVerified" @type="setTargetType" @select="setTargetId" />
        <ChainEndpoint side="dialer" :type="draft.dialer_type" :selected="draft.dialer_id" :items="dialers" :verified="optionsVerified" @type="changeDialer" @select="setDialerId" />
        <div class="flex items-center justify-between flex-wrap gap-3">
          <label class="flex items-center gap-2">{{ uiText('同级排序', 'Order') }}
            <input type="number" step="1" required class="input input-sm w-24" data-testid="chain-sort-order"
              :value="Number.isNaN(draft.sort_order) ? '' : draft.sort_order" :aria-invalid="!Number.isSafeInteger(draft.sort_order)"
              @input="setSortOrder(($event.target as HTMLInputElement).valueAsNumber)" />
          </label>
          <label class="flex items-center gap-2">
            <input type="checkbox" class="toggle toggle-sm toggle-primary" :checked="draft.enabled" data-testid="chain-enabled" @change="setEnabled(!draft.enabled)" />{{ uiText('启用', 'Enabled') }}
          </label>
        </div>
        <label class="space-y-1 min-w-0">{{ uiText('备注', 'Note') }}
          <input type="text" maxlength="200" class="input input-sm w-full" data-testid="chain-note" :value="draft.note" @input="setNote(($event.target as HTMLInputElement).value)" />
        </label>
      </fieldset>
      <section class="csp-section space-y-3" data-testid="chain-preview-card" :aria-busy="previewLoading">
        <h3 class="csp-section-title">{{ uiText('当前绑定预览', 'Binding preview') }}</h3>
        <div v-if="previewLoading" class="skeleton h-12" role="status" :aria-label="uiText('预览中', 'Previewing')" />
        <div v-else-if="previewError" data-testid="chain-preview-error" class="space-y-2">
          <p v-if="isPreviewStale" class="text-warning" data-testid="chain-preview-stale">{{ uiText('配置已变更，预览已过期。', 'Configuration changed. Preview out of date.') }}</p>
          <p v-else class="text-error">{{ displayText(previewError) }}</p>
          <button v-if="!isPreviewStale" type="button" class="btn btn-sm csp-btn-subtle" :disabled="busy" data-testid="chain-preview-retry" @click="triggerPreview(true)">{{ uiText('重试预览', 'Retry preview') }}</button>
        </div>
        <template v-else-if="effect">
          <dl class="grid grid-cols-2 sm:grid-cols-4 gap-3">
            <div v-for="[label, count] in stats" :key="label"><dt class="text-xs text-[var(--csp-text-muted)]">{{ label }}</dt><dd class="text-lg tabular-nums">{{ count ?? '—' }}</dd></div>
          </dl>
          <p v-if="effect.chain_samples?.length">{{ uiText('生效样本：', 'Winning samples: ') }}{{ effect.chain_samples.map(displayText).join(', ') }}</p>
          <p v-if="effect.skip_samples?.length">{{ uiText('跳过样本：', 'Skipped samples: ') }}{{ effect.skip_samples.map(displayText).join(', ') }}</p>
          <p v-for="(diagnostic, index) in effect.diagnostics" :key="index" class="text-warning">{{ displayText(diagnostic.message) }}</p>
        </template>
        <p v-else class="text-[var(--csp-text-muted)]">{{ draft.enabled ? uiText('当前绑定暂无预览结果', 'No result for this binding') : uiText('此绑定已停用', 'Binding disabled') }}</p>
      </section>
      <section v-if="conflictState || isPreviewStale" data-testid="chain-conflict-alert" class="space-y-3" role="alert">
        <h3 class="font-medium">{{ uiText('绑定已在其他位置修改，草稿已保留。', 'Binding changed elsewhere. Draft retained.') }}</h3>
        <p>{{ uiText('保留修改会将整个草稿应用到新版本，仍需手动保存。', 'Keeping changes rebases the full draft. It does not save automatically.') }}</p>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="chain-conflict-rebase-btn" :disabled="busy" @click="$emit('rebase')">{{ uiText('保留修改并重试预览', 'Keep changes and preview') }}</button>
          <button type="button" class="btn btn-sm btn-ghost" data-testid="chain-conflict-reload-btn" :disabled="busy" @click="$emit('reload')">{{ uiText('放弃并重读', 'Discard and reload') }}</button>
        </div>
        <p v-if="recoveryError" class="text-error" data-testid="chain-recovery-error">{{ recoveryError }}</p>
      </section>
    </div>
    <template #footer>
      <div class="w-full space-y-2">
        <p v-if="saveError" data-testid="chain-save-error" class="text-sm text-error [overflow-wrap:anywhere]" role="alert">{{ saveError }}</p>
        <div class="flex items-center flex-wrap justify-end gap-2">
          <span v-if="isDirty" class="mr-auto text-xs text-warning">{{ uiText('未保存', 'Unsaved') }}</span>
          <button type="button" class="btn btn-sm btn-ghost" data-testid="chain-cancel-btn" :disabled="busy" @click="$emit('close')">{{ uiText('取消', 'Cancel') }}</button>
          <button type="button" class="btn btn-sm btn-primary" data-testid="chain-save-btn" :disabled="busy" @click="save()">{{ saving ? uiText('保存中…', 'Saving…') : uiText('保存绑定', 'Save binding') }}</button>
        </div>
      </div>
    </template>
  </Drawer>
</template>
