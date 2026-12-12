<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MagnifyingGlassIcon } from '@heroicons/vue/24/outline'
import { displayName } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import type { OptionItem, ProxyChainTargetType } from './types'

const props = defineProps<{
  side: 'target' | 'dialer'
  type: ProxyChainTargetType
  selected: string
  items: OptionItem[]
  verified: boolean
}>()
defineEmits<{ type: [value: ProxyChainTargetType]; select: [id: string] }>()
const search = ref('')
const limit = ref(50)
const target = computed(() => props.side === 'target')
const label = computed(() => target.value ? uiText('出口目标', 'Target') : uiText('前置跳板', 'Dialer'))
const matches = computed(() => {
  const term = search.value.trim().toLocaleLowerCase()
  return props.items.filter(item => !term || `${item.name} ${item.id}`.toLocaleLowerCase().includes(term))
})
const visible = computed(() => matches.value.slice(0, limit.value))
const pinned = computed(() => !visible.value.some(item => item.id === props.selected))
const current = computed(() => props.items.find(item => item.id === props.selected))
function name(item: OptionItem) {
  return displayName(item.name, uiText('未命名', 'Unnamed'), item.id)
}
watch(() => props.type, () => { search.value = ''; limit.value = 50 })
watch(search, () => { limit.value = 50 })
</script>

<template>
  <div class="space-y-2 min-w-0">
    <div class="flex flex-wrap gap-2 items-center justify-between">
      <label class="font-medium" :for="`chain-${side}-id`">{{ label }}</label>
      <select class="select select-sm w-auto max-w-full" :aria-label="label + uiText('类型', ' type')" :value="type" :data-testid="`chain-${side}-type`" @change="$emit('type', ($event.target as HTMLSelectElement).value as ProxyChainTargetType)">
        <option v-if="target" value="subscription">{{ uiText('订阅', 'Subscription') }}</option>
        <option value="node_group">{{ uiText('策略组', 'Group') }}</option>
        <option value="node">{{ uiText('单节点', 'Node') }}</option>
      </select>
    </div>
    <label class="input input-sm w-full min-w-0">
      <MagnifyingGlassIcon class="size-4 shrink-0" />
      <input v-model="search" type="search" :aria-label="uiText('搜索', 'Search ') + label" :placeholder="uiText('搜索', 'Search ') + label" :data-testid="`chain-${side}-search`" />
      <span role="status" class="text-xs tabular-nums">{{ verified || items.length ? matches.length : '—' }}</span>
    </label>
    <select :id="`chain-${side}-id`" class="select select-sm w-full min-w-0" :value="selected" :data-testid="`chain-${side}-id`" @change="$emit('select', ($event.target as HTMLSelectElement).value)">
      <option v-if="pinned" :value="selected">{{ current ? name(current) : !selected ? uiText('请选择', 'Select') : label + (verified ? uiText('已失效', ' unavailable') : uiText('待确认', ' unverified')) }}</option>
      <option v-for="item in visible" :key="item.id" :value="item.id">{{ name(item) }}</option>
    </select>
    <p v-if="search && !matches.length" class="text-xs text-[var(--csp-text-muted)]">{{ uiText('没有匹配项，当前选择保持不变。', 'No match. Selection unchanged.') }}</p>
    <button v-if="matches.length > limit" type="button" class="btn btn-sm btn-ghost" @click="limit += 50">{{ uiText('显示更多', 'Show more') }} {{ limit }} / {{ matches.length }}</button>
  </div>
</template>
