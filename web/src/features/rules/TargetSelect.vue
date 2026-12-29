<script setup lang="ts">
import { computed, ref } from 'vue'
import { t } from '@/locale'
import { builtins, type Group } from '../policy/model'
const props = defineProps<{modelValue:string; groups:Group[]; disabled?:boolean}>()
const emit = defineEmits<{'update:modelValue':[value:string]}>()
const search = ref('')
const matches = computed(() => props.groups.filter(group => group.id === props.modelValue || group.name.toLowerCase().includes(search.value.toLowerCase())))
const missing = computed(() => !!props.modelValue && !builtins.includes(props.modelValue) && !props.groups.some(group => group.id === props.modelValue))
</script>
<template>
  <div class="target-picker stack">
    <label class="field">{{ t('查找去向','Find destination') }}<input v-model="search" type="search" :disabled="disabled" :placeholder="t('搜索策略组名称','Search group names')" autocomplete="off"></label>
    <label class="field">{{ t('去向','Destination') }}<select :value="modelValue" :disabled="disabled" required @change="emit('update:modelValue',($event.target as HTMLSelectElement).value)">
      <option value="" disabled>{{ t('请选择去向','Choose a destination') }}</option>
      <option v-if="missing" :value="modelValue" disabled>{{ t('目标已失效，请重新选择','Missing destination — choose another') }}</option>
      <optgroup :label="t('内置动作','Built-in actions')"><option v-for="target in builtins" :key="target" :value="target">{{ target }}</option></optgroup>
      <optgroup :label="t('策略组','Policy groups')"><option v-for="group in matches" :key="group.id" :value="group.id">{{ group.name }}</option></optgroup>
    </select></label>
    <p v-if="missing" class="missing" role="status">{{ t('不会自动改为直连。请明确选择一个可用去向。','No automatic DIRECT fallback. Explicitly choose an available destination.') }}</p>
  </div>
</template>
<style scoped>.stack { gap:10px }.missing { color:var(--danger) }</style>
