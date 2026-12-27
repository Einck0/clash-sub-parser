<script setup lang="ts">
import { reactive } from 'vue'
import { t } from '@/locale'
import { Notice } from '@/ui'
import { format, type Document } from './document'
import type { Conflict } from './editor'

const props = defineProps<{ data: Conflict; revision: number }>()
const emit = defineEmits<{ merge: [choices: Map<string, 'local' | 'remote'>] }>()
const choices = reactive(new Map<string, 'local' | 'remote'>())
function documents(): [string, Document][] {
  return [
    [`${t('基线', 'Baseline')} r${props.revision}`, props.data.baseline],
    [t('本地草稿', 'Local draft'), props.data.local],
    [`${t('远端', 'Remote')} r${props.data.remote.revision}`, props.data.latest],
  ]
}
</script>

<template>
  <section class="stack">
    <Notice tone="warning">{{ t('远端已更改。不同字段将自动合并；同一字段的不同改动需选定一侧，映射顺序一起保留。合并后重新校验，不会自动提交。', 'Remote changes detected. Separate changes merge automatically. Choose a side for overlapping fields, including mapping order. Merging revalidates without submitting.') }}</Notice>
    <div class="versions">
      <div v-for="([title, doc]) in documents()" :key="title">
        <h2>{{ title }}</h2><pre tabindex="0">{{ format(doc) }}</pre>
      </div>
    </div>
    <section v-for="(key, i) in data.keys" :key="key" class="stack">
      <h3>{{ key }}</h3>
      <div class="versions">
        <div v-for="([title, doc], j) in documents()" :key="title">
          <label v-if="j" class="row">
            <input type="radio" :name="`pick-${i}`" :checked="choices.get(key) === (j === 1 ? 'local' : 'remote')" @change="choices.set(key, j === 1 ? 'local' : 'remote')" />
            {{ title }}
          </label>
          <div v-else class="row muted">{{ title }}</div>
          <pre tabindex="0">{{ doc.has(key) ? format(doc.get(key)!) : t('未指定', 'Unspecified') }}</pre>
        </div>
      </div>
    </section>
    <div class="row">
      <button class="primary" :disabled="choices.size !== data.keys.length" @click="emit('merge', choices)">{{ t('合并并重新校验', 'Merge and validate') }}</button>
      {{ t('已选择', 'Resolved') }} {{ choices.size }} / {{ data.keys.length }}
    </div>
  </section>
</template>

<style scoped>
.versions { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:12px }
.row { min-height:44px }
pre { max-height:20rem; overflow:auto; padding:12px; background:var(--surface); margin-top:8px; white-space:pre-wrap }
@media (max-width:850px) { .versions { grid-template-columns:minmax(0,1fr) } }
</style>
