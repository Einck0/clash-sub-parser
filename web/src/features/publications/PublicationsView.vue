<script setup lang="ts">
import { ref } from 'vue'
import { t } from '@/locale'
import { PageHeader } from '@/ui'
import DirectLinks from './DirectLinks.vue'
import LiveLinks from './LiveLinks.vue'
import Preview from './Preview.vue'

const preview = ref<InstanceType<typeof Preview>>()
</script>

<template>
  <PageHeader :title="t('导出与链接','Exports & links')"
    :description="t('客户端每次拉取都会使用最新保存的配置。','Clients receive the latest saved configuration on each request.')">
    <button @click="preview?.focusClient()">{{ t('前往即时预览','Go to preview') }}</button>
  </PageHeader>
  <div class="exports">
    <DirectLinks />
    <LiveLinks />
    <Preview ref="preview" />
  </div>
</template>

<style scoped>
.exports { display:grid; grid-template-columns:minmax(0,1fr); gap:24px; overflow-wrap:anywhere }
</style>
