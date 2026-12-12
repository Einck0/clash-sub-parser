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
    class="csp-empty-state py-10 px-4 text-center flex flex-col items-center justify-center min-w-0 [overflow-wrap:anywhere]"
    data-testid="empty-state"
  >
    <!-- Icon Slot / Prop -->
    <div
      v-if="icon || $slots.icon"
      class="size-10 rounded-full bg-[var(--csp-surface-tint)] flex items-center justify-center mb-3 text-primary"
      aria-hidden="true"
    >
      <slot name="icon">
        <component :is="icon" class="w-5 h-5" />
      </slot>
    </div>

    <!-- Title -->
    <h3 class="font-medium text-base text-base-content">
      <slot name="title">{{ title }}</slot>
    </h3>

    <!-- Description -->
    <p
      v-if="description || $slots.description"
      class="mt-1 text-[13px] text-[var(--csp-text-muted)] max-w-lg mx-auto leading-relaxed"
    >
      <slot name="description">{{ description }}</slot>
    </p>

    <!-- Action Button Slot / Prop -->
    <div v-if="actionLabel || $slots.action" class="mt-3.5">
      <slot name="action">
        <button
          type="button"
          class="btn btn-primary min-h-11 max-w-full h-auto py-2 gap-1.5 touch-manipulation"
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
