<script setup lang="ts">
withDefaults(defineProps<{ busy?: boolean; disabled?: boolean; variant?: 'primary' | 'quiet'; type?: 'button' | 'submit' | 'reset' }>(), { type: 'button', variant: 'quiet' })
</script>
<template>
  <button :type="type" class="button" :class="`button--${variant}`" :disabled="disabled || busy" :aria-busy="busy || undefined"><slot /></button>
</template>
