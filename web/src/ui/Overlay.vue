<script setup lang="ts">
import { ref, useId } from 'vue'
import { t } from '@/locale'
import { useLayer } from './layers'

const props = defineProps<{
  open: boolean
  title: string
  kind?: 'drawer' | 'dialog'
  busy?: boolean
  anchor?: HTMLElement | null
}>()
const emit = defineEmits<{ close: [] }>()
const root = ref<HTMLElement | null>(null)
const label = useId()
function close() { if (!props.busy) emit('close') }
useLayer(root, close, () => props.anchor ?? null)
</script>

<template>
  <Teleport to="body">
    <div v-if="open" ref="root" class="layer" :class="kind || 'drawer'" role="dialog" aria-modal="true"
         tabindex="-1" :aria-labelledby="label" @click.self="close">
      <section class="layer-panel">
        <header class="layer-header">
          <h2 :id="label">{{ title }}</h2>
          <button type="button" class="ghost square" :disabled="busy" :aria-label="t('关闭','Close')" @click="close">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 5l14 14M19 5L5 19"/></svg>
          </button>
        </header>
        <div class="layer-body"><slot /></div>
        <footer v-if="$slots.footer" class="layer-footer"><slot name="footer" /></footer>
      </section>
    </div>
  </Teleport>
</template>
