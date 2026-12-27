<script setup lang="ts">
import { useRoute } from 'vue-router'
import { api } from '@/api/client'
import { t } from '@/locale'
import { Notice } from '@/ui'
import { useRead } from '../probes/reads'
import { path } from './inventory'
import type { Detail } from './evidence'
import InventoryList from './InventoryList.vue'
import ConnectionEditor from './ConnectionEditor.vue'
import NodeDetails from './NodeDetails.vue'

const route = useRoute()
const id = String(route.params.id || '')
const editing = route.params.action === 'edit'
const { data, error, refresh } = useRead(async signal => id ? api.get<Detail>(`${path}/${encodeURIComponent(id)}`,{signal}) : undefined,
  () => !!id && !editing)
</script>
<template>
  <InventoryList v-if="!id" />
  <template v-else>
    <Notice v-if="error" tone="error" @retry="refresh">{{ error }} {{ data ? t('当前显示上次读取。','Showing previous read.') : '' }}</Notice>
    <ConnectionEditor v-if="data && editing" :node="data.node" />
    <NodeDetails v-else-if="data" :node="data.node" :stale="!!error" @refresh="refresh" />
    <p v-else-if="!error" role="status">{{ t('读取节点中…','Loading node…') }}</p>
  </template>
</template>
