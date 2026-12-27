<script setup lang="ts">
import { ref } from 'vue'
import { t } from '@/locale'
import Overlay from './Overlay.vue'

defineProps<{ count?: number }>()
const show = ref(false)
</script>

<template>
  <div class="toolbar">
    <slot />
    <button v-if="$slots.filters" type="button" class="filter-toggle" aria-haspopup="dialog" :aria-expanded="show" @click="show = true">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2 6h4m4 0h12M2 12h12m4 0h4M2 18h6m4 0h10M8 3v6m8 0v6m-6 0v6"/></svg>
      {{ t('筛选','Filters') }}<span class="mono">{{ count || '' }}</span>
    </button>
    <Overlay v-if="$slots.filters" :open="show" :title="t('筛选','Filters')" @close="show = false">
      <div class="stack"><slot name="filters" /></div>
      <template #footer><button type="button" class="primary" @click="show = false">{{ t('完成','Done') }}</button></template>
    </Overlay>
  </div>
</template>
