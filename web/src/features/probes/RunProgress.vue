<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/locale'
import { type Run } from './tasks'
const props = defineProps<{run:Run; full?:boolean}>()
const progress = computed(() => props.run.progress_available ? props.run.progress : undefined)
const finished = computed(() => {
  const p = progress.value
  return p ? p.completed + p.skipped + p.failed + p.cancelled + p.expired : 0
})
</script>
<template>
  <div v-if="progress" class="counts">
    <div class="row">
      <progress v-if="progress.total" :aria-label="t('已结束执行项','Finished items')" :value="finished" :max="progress.total" />
      <span>{{ finished }} / {{ progress.total }} {{ t('项已结束','items finished') }}</span>
    </div>
    <div v-if="full" class="row">
      <span>{{ t('待调度','Pending') }} {{ progress.pending }}</span>
      <span>{{ t('排队','Queued') }} {{ progress.queued }}</span>
      <span>{{ t('检测中','Running') }} {{ progress.running }}</span>
      <span>{{ t('已执行','Completed') }} {{ progress.completed }}</span>
      <span>{{ t('跳过','Skipped') }} {{ progress.skipped }}</span>
      <span>{{ t('执行失败','Failed') }} {{ progress.failed }}</span>
      <span>{{ t('取消','Cancelled') }} {{ progress.cancelled }}</span>
      <span>{{ t('超时','Expired') }} {{ progress.expired }}</span>
    </div>
  </div>
  <span v-else class="muted">{{ t('没有执行进度记录','Progress unavailable') }}</span>
</template>
<style scoped>
.counts { font-variant-numeric:tabular-nums }
progress { width:7rem; max-width:100%; accent-color:var(--accent) }
</style>
