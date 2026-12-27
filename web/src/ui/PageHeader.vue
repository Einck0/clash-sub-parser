<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <header class="page-heading">
    <div><h1>{{ title }}</h1><p v-if="description" class="muted">{{ description }}</p></div>
    <div v-if="$slots.default" class="row"><slot /></div>
  </header>
</template>
