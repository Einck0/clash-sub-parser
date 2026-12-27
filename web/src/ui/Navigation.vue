<script setup lang="ts">
import { useRoute } from 'vue-router'
import { t } from '@/locale'
import { sections, pageName, listLocation } from '@/router'

const route = useRoute()
const emit = defineEmits<{ navigate: [] }>()
</script>

<template>
  <nav class="section-nav" :aria-label="t('主导航','Main navigation')">
    <div v-for="group in sections" :key="group.items[0]">
      <h2 v-if="group.label()">{{ group.label() }}</h2>
      <RouterLink v-for="item in group.items" :key="item" :to="listLocation(item)"
        :aria-current="route.meta.section === item ? 'page' : undefined" :class="{ current: route.meta.section === item }" @click="emit('navigate')">
        {{ pageName(item) }}
      </RouterLink>
    </div>
  </nav>
</template>
