<script setup lang="ts">
import type { Component } from 'vue'

export interface EmptyStateProps {
  icon?: Component
  title: string
  description?: string
  actionLabel?: string
}

export interface EmptyStateEmits {
  (e: 'action'): void
}

withDefaults(defineProps<EmptyStateProps>(), {
  icon: undefined,
  description: '',
  actionLabel: '',
})

const emit = defineEmits<EmptyStateEmits>()
</script>

<template>
  <div
    class="csp-empty-state p-6 sm:p-8 text-center flex flex-col items-center justify-center transition-colors min-w-0"
    data-testid="empty-state"
  >
    <!-- Icon Slot / Prop -->
    <div
      v-if="icon || $slots.icon"
      class="w-10 h-10 rounded-lg bg-[var(--csp-surface)] border border-[var(--csp-border)] flex items-center justify-center mb-2.5 text-primary/80"
    >
      <slot name="icon">
        <component :is="icon" class="w-5 h-5" />
      </slot>
    </div>

    <!-- Title -->
    <h3 class="font-semibold text-sm sm:text-base text-base-content tracking-tight">
      <slot name="title">{{ title }}</slot>
    </h3>

    <!-- Description -->
    <p
      v-if="description || $slots.description"
      class="mt-1.5 text-xs sm:text-sm text-base-content/70 max-w-lg mx-auto leading-relaxed"
    >
      <slot name="description">{{ description }}</slot>
    </p>

    <!-- Action Button Slot / Prop -->
    <div v-if="actionLabel || $slots.action" class="mt-3.5">
      <slot name="action">
        <button
          type="button"
          class="btn btn-primary btn-sm gap-1.5 touch-manipulation"
          @click="emit('action')"
        >
          <slot name="action-icon" />
          <span>{{ actionLabel }}</span>
        </button>
      </slot>
    </div>

    <slot />
  </div>
</template>
