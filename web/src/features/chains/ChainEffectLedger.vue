<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MagnifyingGlassIcon, PencilSquareIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'
import type { EffectNode, OptionsResult } from './types'

const props = defineProps<{
  nodes: EffectNode[]
  options?: OptionsResult
  loading?: boolean
  loaded?: boolean
  stale?: boolean
  error?: string | null
  editableIds?: Set<string>
}>()
defineEmits<{ retry: []; edit: [id: string] }>()
const search = ref('')
const filter = ref<'total' | 'chained' | 'direct'>('total')
const limit = ref(50)
const chained = computed(() => props.nodes.filter(node => node.dialer_proxy).length)
const filters = computed(() => [
  { id: 'total', label: uiText('全部', 'All'), count: props.nodes.length },
  { id: 'chained', label: uiText('有跳板', 'Chained'), count: chained.value },
  { id: 'direct', label: uiText('无跳板', 'No dialer'), count: props.nodes.length - chained.value },
] as const)
const names = computed(() => new Map([...(props.options?.nodes || []), ...(props.options?.groups || [])].map(item => [item.id, item.name])))
function dialer(id?: string) {
  if (!id) return uiText('无跳板', 'No dialer')
  const name = names.value.get(id)
  return displayName(name ?? id, uiText('已配置跳板', 'Dialer configured'), name ? id : undefined)
}
function source(kind?: string) {
  switch (kind) {
    case 'node': return uiText('单节点绑定', 'Node binding')
    case 'node_group': return uiText('策略组绑定', 'Group binding')
    case 'subscription': return uiText('订阅绑定', 'Subscription binding')
    default: return displayText(kind) || uiText('未绑定', 'Unbound')
  }
}
const filtered = computed(() => {
  const term = search.value.trim().toLocaleLowerCase()
  return props.nodes.filter(node => {
    if (filter.value !== 'total' && !!node.dialer_proxy !== (filter.value === 'chained')) return false
    return !term || [node.display_name, node.logical_id, node.dialer_proxy, dialer(node.dialer_proxy), source(node.chain_source)]
      .some(value => value?.toLocaleLowerCase().includes(term))
  })
})
watch([search, filter], () => { limit.value = 50 })
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm [overflow-wrap:anywhere]" data-testid="chain-effect-ledger" :aria-busy="loading">
    <h2 class="sr-only">{{ uiText('节点连接路径', 'Node connection paths') }}</h2>
    <div class="flex items-center flex-wrap gap-3">
      <label class="input input-sm flex-1 basis-56 min-w-0 max-w-md">
        <MagnifyingGlassIcon class="size-4 shrink-0" />
        <input v-model="search" type="search" :aria-label="uiText('搜索生效台账', 'Search resolved ledger')" :placeholder="uiText('节点、跳板或来源', 'Node, dialer or source')" data-testid="ledger-search-input" />
      </label>
      <div class="flex flex-wrap gap-1" data-testid="ledger-filter-status">
        <button v-for="item in filters" :key="item.id" type="button" class="btn btn-sm tabular-nums" :class="item.id === filter ? 'csp-btn-subtle text-primary' : 'btn-ghost'" :disabled="!loaded" :aria-pressed="item.id === filter" :data-testid="`ledger-${item.id}-count`" @click="filter = item.id">
          {{ item.label }} {{ loaded ? item.count : '—' }}
        </button>
      </div>
    </div>
    <div v-if="error" role="alert" class="alert alert-error flex flex-wrap" data-testid="ledger-error">
      <span class="flex-1 basis-56">{{ displayText(error) }}</span>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="loading" data-testid="ledger-retry" @click="$emit('retry')">{{ uiText('重试', 'Retry') }}</button>
    </div>
    <p v-if="loading" role="status">{{ loaded ? uiText('正在更新，暂时显示上次结果…', 'Refreshing; showing previous results…') : uiText('正在读取路径…', 'Loading paths…') }}</p>
    <p v-else-if="!loaded" data-testid="ledger-unverified" role="status">{{ uiText('节点数量尚未确认。', 'Node counts unknown.') }}</p>
    <p v-else-if="error || stale" class="text-warning" role="status" data-testid="ledger-previous-data">{{ uiText('仍显示上次成功读取的连接路径。', 'Showing previously read paths.') }}</p>
    <template v-if="loaded">
      <p v-if="search" role="status" class="text-xs text-[var(--csp-text-muted)]">{{ uiText('匹配', 'Matches') }} {{ filtered.length }} / {{ nodes.length }}</p>
      <div v-if="filtered.length" class="csp-data-surface">
        <div class="path-row hidden md:grid text-xs text-[var(--csp-text-muted)]"><span>{{ uiText('节点', 'Node') }}</span><span>{{ uiText('前置跳板', 'Upstream dialer') }}</span><span>{{ uiText('生效来源', 'Source') }}</span></div>
        <div v-for="node in filtered.slice(0, limit)" :key="node.logical_id" class="path-row grid csp-ledger-row" :data-testid="`ledger-node-row-${node.logical_id}`">
          <h3 class="font-medium">{{ displayName(node.display_name, uiText('未命名节点', 'Unnamed node'), node.logical_id) }}</h3>
          <p :class="{ 'text-[var(--csp-text-muted)]': !node.dialer_proxy }"><span class="md:hidden">{{ uiText('跳板：', 'Dialer: ') }}</span>{{ dialer(node.dialer_proxy) }}</p>
          <p class="text-xs text-[var(--csp-text-muted)]">{{ source(node.chain_source) }}</p>
          <button v-if="node.chain_binding_id && editableIds?.has(node.chain_binding_id)" type="button" class="btn btn-sm btn-square btn-ghost max-md:col-start-2 max-md:row-start-1" :title="uiText('编辑源绑定', 'Edit source binding')" :aria-label="uiText('编辑源绑定：', 'Edit source binding: ') + displayName(node.display_name, uiText('未命名节点', 'Unnamed node'), node.logical_id)" :data-testid="`ledger-edit-${node.logical_id}`" @click="$emit('edit', node.chain_binding_id)"><PencilSquareIcon class="size-4" /></button>
        </div>
      </div>
      <p v-else class="py-6 text-center">{{ nodes.length ? uiText('无匹配节点', 'No matching nodes') : uiText('当前没有节点', 'No nodes') }}</p>
      <button v-if="filtered.length > limit" type="button" class="btn btn-ghost btn-sm" data-testid="ledger-show-more" @click="limit += 50">{{ uiText('显示更多节点', 'More nodes') }} ({{ limit }}/{{ filtered.length }})</button>
    </template>
  </section>
</template>

<style scoped>
.path-row { grid-template-columns: minmax(0, 1fr) 2rem; align-items: center; gap: .5rem; padding: .75rem 1rem; }
@media (max-width: 47.99rem) { .path-row p { grid-column: 1 / -1; } }
@media (min-width: 48rem) { .path-row { grid-template-columns: repeat(2, minmax(0, 2fr)) minmax(0, 1fr) 2rem; } }
</style>
