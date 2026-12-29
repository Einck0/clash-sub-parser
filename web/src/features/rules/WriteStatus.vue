<script setup lang="ts">
import { t } from '@/locale'
import { Notice } from '@/ui'
defineProps<{message:string; error:string; review?:string; busy:boolean}>()
const emit = defineEmits<{reread:[]; acknowledge:[]}>()
</script>
<template>
  <Notice v-if="message || error" :tone="error ? 'error' : 'warning'">
    {{ message }} {{ error }}
    <button v-if="review || error" type="button" :disabled="busy" @click="emit('reread')">{{ t('读取最新数据','Load latest data') }}</button>
    <button v-if="review === 'compare' && !error" type="button" :disabled="busy" @click="emit('acknowledge')">{{ t('已核对，继续编辑','Compared — continue editing') }}</button>
  </Notice>
</template>
