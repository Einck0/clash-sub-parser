<script setup lang="ts">
import { t } from '@/locale'

defineProps<{ index: number; count: number; label: string }>()
const emit = defineEmits<{ move: [to: number]; remove: [] }>()
</script>

<template>
  <div class="order-actions">
    <button type="button" class="ghost" :disabled="index === 0" :aria-label="`${t('上移','Move up')} ${label}`" @click="emit('move', index - 1)">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12l7-7 7 7M12 5v15" /></svg>
    </button>
    <button type="button" class="ghost" :disabled="index === count - 1" :aria-label="`${t('下移','Move down')} ${label}`" @click="emit('move', index + 1)">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12l7 7 7-7M12 19V4" /></svg>
    </button>
    <button type="button" class="ghost remove" :aria-label="`${t('删除','Remove')} ${label}`" @click="emit('remove')">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h18M9 6V3h6v3m-9 0 1 15h10l1-15m-8 4v7m4-7v7" /></svg>
    </button>
  </div>
</template>

<style scoped>
.order-actions { display:flex; flex-wrap:wrap }
.order-actions button { min-width:44px; min-height:44px; padding:10px; justify-content:center }
.remove { color:var(--danger) }
svg { width:18px; height:18px; fill:none; stroke:currentColor; stroke-width:1.7 }
</style>
