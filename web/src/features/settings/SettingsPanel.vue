<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <section class="csp-settings-section settings-panel">
    <header class="settings-panel-heading">
      <h2 class="csp-section-title">{{ title }}</h2>
      <p v-if="description" class="text-[13px] leading-relaxed text-[var(--csp-text-muted)]">{{ description }}</p>
      <slot name="summary" />
    </header>
    <div class="min-w-0 space-y-4"><slot /></div>
  </section>
</template>

<style scoped>
.settings-panel { display: grid; gap: 1.25rem; padding: 1.5rem 0; }
.settings-panel-heading { min-width: 0; display: flex; flex-direction: column; gap: .5rem; }
@media (min-width: 1280px) {
  .settings-panel { grid-template-columns: minmax(11rem, 1fr) minmax(0, 2fr); gap: 2rem; }
}
</style>
