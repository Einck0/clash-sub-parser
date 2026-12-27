<script setup lang="ts">
import { useRoute } from 'vue-router'
import TaskList from './TaskList.vue'
import TaskDetails from './TaskDetails.vue'
import ScheduleEditor from './ScheduleEditor.vue'
const route = useRoute()
</script>
<template>
  <TaskList v-if="!route.params.id" />
  <ScheduleEditor v-else-if="route.params.id === 'schedule'" />
  <TaskDetails v-else :id="String(route.params.id)" :batch="route.params.action === 'batch'" />
</template>
