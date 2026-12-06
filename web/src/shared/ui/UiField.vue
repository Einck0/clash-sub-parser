<script setup lang="ts">
import { useId } from 'vue'
defineOptions({ inheritAttrs: false })
defineProps<{ label: string; modelValue: string; error?: string }>()
defineEmits<{ 'update:modelValue': [value: string] }>()
const id = useId()
</script>
<template>
  <div class="field">
    <label :for="id" class="field-label">{{ label }}</label>
    <input :id="id" v-bind="$attrs" :value="modelValue" :aria-invalid="!!error || undefined" :aria-describedby="error ? `${id}-error` : undefined" @input="$emit('update:modelValue', ($event.target as HTMLInputElement).value)" />
    <p v-if="error" :id="`${id}-error`" class="field-error">{{ error }}</p>
  </div>
</template>
