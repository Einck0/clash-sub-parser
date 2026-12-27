<script setup lang="ts">
import { ref } from 'vue'
import { t } from '@/locale'
import Overlay from './Overlay.vue'

defineProps<{ text: string; label?: string }>()
const expanded = ref(false)
</script>

<template>
  <button type="button" class="read-more" aria-haspopup="dialog" :aria-label="`${label || t('查看全文','Show full text')}: ${text}`" @click.stop="expanded = true">{{ text }}</button>
  <Overlay :open="expanded" kind="dialog" :title="label || t('全文','Full text')" @close="expanded = false">
    <div class="full-text">{{ text }}</div>
  </Overlay>
</template>

<style scoped>
.read-more { display: block; padding: 0; width: 100%; max-width: 100%; color: var(--accent); background: none; text-align: start; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.read-more:hover { text-decoration: underline; }
.full-text { white-space: pre-wrap; user-select: text; }
</style>
