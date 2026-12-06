<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import FilterEditor from './FilterEditor.vue'
import { allGroups, assertPage, moveItem, newSource, type CandidateNode, type Page, type SourceDraft, type SourceKind } from './groupModel'
const props = defineProps<{ modelValue: SourceDraft[]; groupId: string; disabled: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: SourceDraft[]] }>()
const { t } = useI18n()
const { api, session } = useServices()
const kinds: SourceKind[] = ['manual_node', 'group_ref', 'group_nodes', 'regex', 'filter', 'typed_builtin']
const addKind = ref<SourceKind>('manual_node')
const nodeSearch = ref('')
const nodePage = ref(1)
watch(nodeSearch, () => { nodePage.value = 1 })
const groups = useQuery({ queryKey: computed(() => ['groups', 'candidates', session.epoch.value]), enabled: session.canRead, queryFn: ({ signal }) => allGroups(api, signal) })
const nodes = useQuery({ queryKey: computed(() => ['groups', 'node-candidates', session.epoch.value, nodeSearch.value, nodePage.value]), enabled: computed(() => session.canRead.value && props.modelValue.some(s => s.kind === 'manual_node')),
  queryFn: async ({ signal }) => {
    const data = assertPage(await api.get<Page<CandidateNode>>('/api/v1/nodes', { signal, params: { search: nodeSearch.value, page: nodePage.value, page_size: 50 } }))
    return { ...data, items: data.items.map(n => ({ logical_id: n.logical_id, display_name: n.display_name, protocol: n.protocol })) }
  } })
const dragging = ref<string | null>(null)
function update(index: number, patch: Partial<SourceDraft>) { emit('update:modelValue', props.modelValue.map((source, i) => i === index ? { ...source, ...patch } : source)) }
function reorder(from: number, to: number) { if (!props.disabled) emit('update:modelValue', moveItem(props.modelValue, from, to)) }
function drop(index: number) { const from = props.modelValue.findIndex(s => s.key === dragging.value); dragging.value = null; reorder(from, index) }
function text(event: Event) { return (event.target as HTMLInputElement).value }
</script>
<template>
  <section class="pipeline">
    <div><h3>{{ t('groupDesk.pipeline') }}</h3><p class="muted">{{ t('groupDesk.pipelineNote') }}</p></div>
    <div v-if="modelValue.some(s => s.kind === 'manual_node')" class="candidate-tools">
      <label>{{ t('groupDesk.nodeSearch') }}<input v-model="nodeSearch" type="search" /></label>
      <div class="candidate-pages"><UiButton :disabled="nodePage === 1 || nodes.isFetching.value" @click="nodePage--">{{ t('groupDesk.previous') }}</UiButton><span>{{ t('groupDesk.page', { n: nodePage }) }}</span><UiButton :disabled="!nodes.data.value || nodePage * 50 >= nodes.data.value.total || nodes.isFetching.value" @click="nodePage++">{{ t('groupDesk.next') }}</UiButton></div>
      <p class="muted" role="status">{{ nodes.isFetching.value ? t('groupDesk.candidatesLoading') : t('groupDesk.candidatesNote') }}</p>
      <p v-if="nodes.isError.value" class="field-error">{{ t('groupDesk.candidatesFailed') }} <UiButton @click="nodes.refetch()">{{ t('groupDesk.retry') }}</UiButton></p>
    </div>
    <p v-if="groups.isError.value" class="field-error">{{ t('groupDesk.groupsFailed') }} <UiButton @click="groups.refetch()">{{ t('groupDesk.retry') }}</UiButton></p>
    <ol class="source-list">
      <li v-for="(source, index) in modelValue" :key="source.key" class="source-row" :data-source-key="source.key" @dragover.prevent @drop.prevent="drop(index)">
        <div class="source-heading">
          <span class="source-number">{{ index + 1 }}</span><strong>{{ t(`groupDesk.kinds.${source.kind}`) }}</strong>
          <div class="source-actions">
            <button type="button" class="button drag-handle" :draggable="!disabled" :disabled="disabled" :aria-label="t('groupDesk.drag')" @dragstart="dragging = source.key; $event.dataTransfer?.setData('text/plain', source.key)" @dragend="dragging = null">⠿</button>
            <UiButton :disabled="disabled || index === 0" :aria-label="t('groupDesk.moveUp', { n: index + 1 })" @click="reorder(index, index - 1)">↑</UiButton>
            <UiButton :disabled="disabled || index === modelValue.length - 1" :aria-label="t('groupDesk.moveDown', { n: index + 1 })" @click="reorder(index, index + 1)">↓</UiButton>
            <UiButton :disabled="disabled" @click="emit('update:modelValue', modelValue.filter(s => s.key !== source.key))">{{ t('groupDesk.remove') }}</UiButton>
          </div>
        </div>
        <fieldset :disabled="disabled" class="source-inputs">
          <label>{{ t('groupDesk.operation') }}<select :value="source.operation" @change="update(index, { operation: text($event) as 'add' | 'remove' })"><option value="add">{{ t('groupDesk.addOperation') }}</option><option value="remove">{{ t('groupDesk.removeOperation') }}</option></select></label>
          <label v-if="source.kind === 'manual_node'">{{ t('groupDesk.node') }}<select :value="source.node_logical_id" @change="update(index, { node_logical_id: text($event) })"><option value="">{{ t('groupDesk.choose') }}</option><option v-if="source.node_logical_id && !nodes.data.value?.items.some(n => n.logical_id === source.node_logical_id)" :value="source.node_logical_id">{{ source.node_logical_id }}</option><option v-for="node in nodes.data.value?.items" :key="node.logical_id" :value="node.logical_id">{{ node.display_name || node.logical_id }} · {{ node.protocol }}</option></select></label>
          <label v-if="source.kind === 'group_ref' || source.kind === 'group_nodes'">{{ t('groupDesk.group') }}<select :value="source.target_group_id" @change="update(index, { target_group_id: text($event) })"><option value="">{{ t('groupDesk.choose') }}</option><option v-if="source.target_group_id && !groups.data.value?.some(g => g.id === source.target_group_id)" :value="source.target_group_id">{{ source.target_group_id }}</option><option v-for="group in groups.data.value?.filter(g => g.id !== groupId)" :key="group.id" :value="group.id">{{ group.name }}</option></select></label>
          <label v-if="source.kind === 'regex' || source.kind === 'group_nodes'">{{ t('groupDesk.pattern') }}<input :value="source.pattern ?? ''" spellcheck="false" @input="update(index, { pattern: text($event) })" /></label>
          <label v-if="source.kind === 'typed_builtin'">{{ t('groupDesk.builtin') }}<select :value="source.builtin_name" @change="update(index, { builtin_name: text($event) })"><option v-for="action in ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS']" :key="action">{{ action }}</option></select></label>
        </fieldset>
        <p v-if="source.kind === 'regex' || source.kind === 'group_nodes'" class="muted">{{ t('groupDesk.dynamic') }}</p>
        <FilterEditor v-if="source.kind === 'filter' || source.kind === 'group_nodes'" :model-value="source.filter_spec?.conditions ?? []" :disabled="disabled" @update:model-value="update(index, { filter_spec: { conditions: $event } })" />
      </li>
    </ol>
    <p v-if="!modelValue.length" class="muted">{{ t('groupDesk.emptyPipeline') }}</p>
    <div class="pipeline-add"><label>{{ t('groupDesk.sourceType') }}<select v-model="addKind" :disabled="disabled"><option v-for="kind in kinds" :key="kind" :value="kind">{{ t(`groupDesk.kinds.${kind}`) }}</option></select></label><UiButton :disabled="disabled" @click="emit('update:modelValue', [...modelValue, newSource(addKind)])">{{ t('groupDesk.addSource') }}</UiButton></div>
  </section>
</template>
<style scoped>
.pipeline, .source-row { display: grid; gap: 16px; min-width: 0; }
.pipeline h3 { font-size: 16px; }
.source-list { list-style: none; padding: 0; margin: 0; display: grid; gap: 12px; }
.source-row { border: 1px solid var(--line); border-radius: var(--radius-control); padding: 16px; background: var(--surface); }
.source-heading, .source-actions, .candidate-pages { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.source-heading > strong { flex: 1; }
.source-number { color: var(--ink-muted); font-variant-numeric: tabular-nums; }
.source-inputs { border: 0; padding: 0; margin: 0; display: grid; grid-template-columns: minmax(120px, 1fr) minmax(160px, 2fr); gap: 12px; min-width: 0; }
.source-inputs label, .candidate-tools label, .pipeline-add label { display: grid; gap: 4px; min-width: 0; }
.pipeline-add { display: flex; align-items: end; gap: 12px; flex-wrap: wrap; }
.pipeline-add label { flex: 1 1 220px; }
.candidate-tools { display: grid; gap: 12px; padding: 16px; background: var(--surface-muted); border-radius: var(--radius-control); }
.drag-handle { cursor: grab; }
@media (max-width: 600px) { .source-inputs { grid-template-columns: 1fr; } .source-row { padding: 12px; } .source-actions { width: 100%; } }
</style>
