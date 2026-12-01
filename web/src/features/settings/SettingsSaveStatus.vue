<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales/redesign'
const props = defineProps<{ loaded: boolean; dirty: boolean; saving: boolean; loading: boolean; readFailed: boolean }>()
const label = computed(() => props.saving ? uiText('保存中…', 'Saving…') : props.loading ? uiText('读取中…', 'Loading…') : props.readFailed ? uiText('配置未确认，请重读后再保存；草稿保留。', 'Settings unconfirmed. Reload before saving; draft retained.') : props.dirty ? uiText('未保存', 'Unsaved') : props.loaded ? uiText('无未保存修改', 'No unsaved changes') : uiText('尚未读取', 'Not loaded'))
</script>
<template><p role="status" class="text-xs" :class="dirty || readFailed ? 'text-warning' : 'text-base-content/65'" data-testid="settings-save-status">{{ label }}</p></template>
