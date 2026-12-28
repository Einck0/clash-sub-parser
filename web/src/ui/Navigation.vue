<script setup lang="ts">
import { useRoute } from 'vue-router'
import { t } from '@/locale'
import { sections, pageName, listLocation, type Section } from '@/router'

const icons: Record<Section, string> = {
  dashboard: 'M3 3h7v10H3zM14 3h7v6h-7zM14 13h7v8h-7zM3 17h7v4H3z',
  subscriptions: 'M4 5h16v15H4zM8 2h8M8 10h8M8 15h5',
  nodes: 'M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4M6 16v-4h12v4',
  probes: 'M2 12h5l3-8 4 16 3-8h5',
  policy: 'M12 3l10 5-10 5L2 8zM3 13l9 4.5 9-4.5M3 17.5l9 4.5 9-4.5',
  rules: 'M4 5h1M4 12h1M4 19h1M10 5h10M10 12h10M10 19h10',
  dns: 'M2 12a10 10 0 1 0 20 0a10 10 0 1 0-20 0M2 12h20M12 2c-6 5-6 15 0 20 6-5 6-15 0-20',
  chains: 'M9 8l4-4a5 5 0 0 1 7 7l-4 4M8 9l-4 4a5 5 0 0 0 7 7l4-4M8 16l8-8',
  publications: 'M12 3v12M7 10l5 5 5-5M4 14v6h16v-6',
  settings: 'M3 7h4m5 0h9M3 17h9m5 0h4M7 4h5v6H7zM12 14h5v6h-5z',
}

const route = useRoute()
const emit = defineEmits<{ navigate: [] }>()
</script>

<template>
  <nav class="section-nav" :aria-label="t('主导航','Main navigation')">
    <div v-for="group in sections" :key="group.items[0]">
      <h2 v-if="group.label()">{{ group.label() }}</h2>
      <RouterLink v-for="item in group.items" :key="item" :to="listLocation(item)"
        :aria-current="route.meta.section === item ? 'page' : undefined" :class="{ current: route.meta.section === item }" @click="emit('navigate')">
        <svg aria-hidden="true" viewBox="0 0 24 24"><path :d="icons[item]" /></svg>
        {{ pageName(item) }}
      </RouterLink>
    </div>
  </nav>
</template>
