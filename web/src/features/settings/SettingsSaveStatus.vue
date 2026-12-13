<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales/redesign'
const props = defineProps<{ loaded: boolean; dirty: boolean; saving: boolean; loading: boolean; readFailed: boolean }>()
const label = computed(() => {
  if (props.saving) return uiText('保存中…', 'Saving…')
  if (props.loading) return uiText('读取中…', 'Loading…')
  if (props.readFailed) return props.dirty
    ? uiText('配置未确认，已保留草稿。请重新读取后再保存。', 'Settings unconfirmed. Draft retained. Reload before saving.')
    : uiText('配置未确认，请重新读取。', 'Settings unconfirmed. Reload to verify.')
  if (props.dirty) return uiText('未保存', 'Unsaved')
  return props.loaded ? uiText('无未保存修改', 'No unsaved changes') : uiText('尚未读取', 'Not loaded')
})
</script>
<template>
  <p role="status" class="flex items-center gap-2 text-xs" :class="dirty || readFailed ? 'text-warning' : 'text-[var(--csp-text-muted)]'" data-testid="settings-save-status">
    <span v-if="loading || saving" aria-hidden="true" class="loading loading-spinner loading-xs" />{{ label }}
  </p>
</template>
