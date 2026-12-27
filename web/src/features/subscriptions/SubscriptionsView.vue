<script setup lang="ts">
import { useRoute } from 'vue-router'
import SourceLibrary from './SourceLibrary.vue'
import SourceEditor from './SourceEditor.vue'
import ManualImport from './ManualImport.vue'
import EntryReview from './EntryReview.vue'
import { t } from '@/locale'
import { PageHeader } from '@/ui'
import ServerSection from '../settings/ServerSection.vue'
import { computed } from 'vue'
const route=useRoute()
const id=computed(()=>String(route.params.id??''))
</script>

<template>
  <ManualImport v-if="id==='new' && route.params.action==='manual'" />
  <SourceEditor v-else-if="id==='new'||route.params.action==='edit'" :key="id" :id="id" />
  <EntryReview v-else-if="route.params.action==='entries'" :key="id" :id="id" />
  <template v-else-if="id==='fetch-settings'">
    <PageHeader :title="t('订阅抓取','Subscription fetching')" />
    <ServerSection section="subscription-fetch" />
  </template>
  <SourceLibrary v-else :key="id" :id="id" />
</template>
