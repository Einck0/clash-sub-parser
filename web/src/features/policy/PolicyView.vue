<script setup lang="ts">
import { useRoute } from 'vue-router'
import GroupEditor from './GroupEditor.vue'
import GroupList from './GroupList.vue'
const route = useRoute()
</script>
<template>
  <GroupEditor v-if="route.params.id" />
  <GroupList v-else />
</template>
