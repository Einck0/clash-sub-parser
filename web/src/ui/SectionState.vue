<script setup lang="ts">
import { ExclamationCircleIcon } from '@heroicons/vue/24/outline'
import { displayText } from '../utils/displayNames'
import { uiText } from '../locales'

withDefaults(
  defineProps<{
    loading?: boolean
    loaded?: boolean
    error?: string | null
    empty?: boolean
    emptyTitle?: string
    emptyDescription?: string
  }>(),
  {
    loading: false,
    loaded: false,
    error: null,
    empty: false,
    emptyTitle: '',
    emptyDescription: '',
  }
)

defineEmits<{
  (e: 'retry'): void
}>()
</script>

<template>
  <div :aria-busy="loading">
    <p v-if="loaded" class="csp-refresh-state" role="status" data-testid="section-refresh-status">
      <template v-if="loading">{{ uiText('正在更新，保留上次读取的内容…', 'Updating; showing previously loaded content…') }}</template>
      <template v-else-if="error">{{ uiText('更新失败，仍显示上次读取的内容。', 'Update failed; showing previously loaded content.') }}</template>
    </p>
    <!-- Loading State -->
    <div v-if="loading && !loaded" role="status" :aria-label="uiText('正在加载', 'Loading')" class="p-8 flex flex-col items-center justify-center space-y-3" data-testid="section-loading">
      <slot name="loading">
        <span class="loading loading-spinner loading-md text-primary" />
        <span class="text-xs text-base-content/60">{{ uiText('正在加载…', 'Loading…') }}</span>
      </slot>
    </div>

    <!-- Error State -->
    <div v-if="error" role="alert" class="alert alert-error p-3.5 rounded-lg flex flex-wrap items-center justify-between [overflow-wrap:anywhere]" data-testid="section-error">
      <slot name="error" :error="displayText(error)">
        <div class="flex items-center gap-2.5">
          <ExclamationCircleIcon class="w-4 h-4 shrink-0" />
          <span class="text-xs sm:text-sm font-medium">{{ displayText(error) }}</span>
        </div>
        <button
          type="button"
          class="btn btn-xs btn-outline btn-ghost"
          :disabled="loading"
          @click="$emit('retry')"
        >
          {{ uiText('重试', 'Retry') }}
        </button>
      </slot>
    </div>

    <!-- Empty State -->
    <div v-if="empty && (loaded || (!loading && !error))" class="p-6 text-center rounded-lg border border-dashed border-[var(--csp-border-strong)]" data-testid="section-empty">
      <slot name="empty">
        <h4 class="text-sm font-semibold text-base-content/80">{{ emptyTitle || uiText('暂无内容', 'No items found') }}</h4>
        <p v-if="emptyDescription" class="text-xs text-base-content/50 mt-1">{{ emptyDescription }}</p>
      </slot>
    </div>

    <!-- Ready Content -->
    <template v-else-if="loaded || (!loading && !error)">
      <slot />
    </template>
  </div>
</template>
