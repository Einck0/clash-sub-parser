<script setup lang="ts">
withDefaults(
  defineProps<{
    title?: string
    description?: string
    srOnlyTitle?: boolean
  }>(),
  {
    title: '',
    description: '',
    srOnlyTitle: false,
  }
)
</script>

<template>
  <div class="csp-page-toolbar min-w-0 space-y-4 [overflow-wrap:anywhere]" data-testid="page-toolbar">
    <div v-if="title || description || $slots.actions" class="flex min-w-0 flex-wrap items-center justify-between gap-3">
      <div v-if="title || description" class="min-w-0 max-w-full" :class="{ 'flex-1 basis-64': description }">
        <h1 v-if="title" data-testid="toolbar-title" :class="srOnlyTitle ? 'sr-only' : 'text-2xl font-medium leading-tight'">{{ title }}</h1>
        <p v-if="description" class="csp-page-description mt-1 text-[13px] text-[var(--csp-text-muted)]" data-testid="toolbar-description">
          {{ description }}
        </p>
      </div>
      <div v-if="$slots.actions" data-testid="toolbar-actions" class="flex min-w-0 max-w-full flex-wrap items-center gap-2">
        <slot name="actions" />
      </div>
    </div>
    <div v-if="$slots.default" class="flex min-w-0 flex-wrap items-center gap-2" data-testid="toolbar-controls">
      <slot />
    </div>
  </div>
</template>
