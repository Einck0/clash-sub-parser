<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/locale'
const props = defineProps<{ page: number; pageSize: number; total: number; disabled?: boolean }>()
const emit = defineEmits<{ 'update:page': [page: number] }>()
const pages = computed(() => Math.max(1, Math.ceil(props.total / Math.max(1, props.pageSize))))
</script>

<template>
  <nav class="pager row" :aria-label="t('分页','Pagination')">
    <span>{{ t(`共 ${total} 条`, `${total} total`) }}</span>
    <button type="button" :disabled="disabled || page <= 1" @click="emit('update:page', Math.min(page - 1, pages))">{{ t('上一页','Previous') }}</button>
    <span class="mono" aria-live="polite">{{ page }} / {{ pages }}</span>
    <button type="button" :disabled="disabled || page >= pages" @click="emit('update:page', page + 1)">{{ t('下一页','Next') }}</button>
  </nav>
</template>
