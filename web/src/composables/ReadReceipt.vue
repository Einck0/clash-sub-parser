<script setup lang="ts">
import { uiText } from '../locales'

defineProps<{
  at?: string | null
  busy?: boolean
  failed?: boolean
  stale?: boolean
  label?: string
}>()
</script>

<template>
  <p class="text-xs text-base-content/70 break-words" role="status" data-testid="read-receipt">
    <span v-if="label">{{ label }} · </span>
    <template v-if="busy">{{ uiText('正在重新读取；已显示内容尚未确认更新。', 'Reading again; displayed content is not yet confirmed current.') }}</template>
    <template v-else-if="failed">{{ at ? uiText('读取失败，保留上次成功快照。', 'Read failed; the last successful snapshot is retained.') : uiText('尚无成功快照，请重试读取。', 'No successful snapshot yet. Retry the read.') }}</template>
    <template v-else-if="stale">{{ uiText('快照与当前修订不一致，请重新读取。', 'Snapshot does not match the current revision. Reload it.') }}</template>
    <template v-else-if="at">{{ uiText('视图已同步', 'View synchronized') }}</template>
    <template v-else>{{ uiText('尚未同步', 'Not synchronized yet') }}</template>
    <time v-if="at" :datetime="at" class="tabular-nums"> · {{ new Date(at).toLocaleString() }}</time>
  </p>
</template>
