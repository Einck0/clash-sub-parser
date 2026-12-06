<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import { FILTER_FIELDS, PROBE_KINDS, PLATFORMS, operators, choices, newCondition, validateCondition, validateFilter, type FilterCondition, type FilterField, type FilterOp, type ProbeKind } from './filterModel'
const props = withDefaults(defineProps<{ modelValue: FilterCondition[]; disabled?: boolean; maxConditions?: number }>(), { disabled: false, maxConditions: 32 })
const emit = defineEmits<{ 'update:modelValue': [value: FilterCondition[]]; invalid: [value: boolean] }>()
const { t } = useI18n()
const { api, session } = useServices()
let nextKey = 0
const keys = ref<number[]>([])
watch(() => props.modelValue.length, length => { while (keys.value.length < length) keys.value.push(++nextKey); keys.value.length = length }, { immediate: true })
watch(() => props.modelValue, value => emit('invalid', !validateFilter(value)), { deep: true, immediate: true })
const needsSources = computed(() => props.modelValue.some(c => c.field === 'source_subscription_ids'))
const sources = useQuery({ queryKey: computed(() => ['groups', 'filter-sources', session.epoch.value]), enabled: computed(() => session.canRead.value && needsSources.value), queryFn: async ({ signal }) => {
  const result: { id: string; name: string }[] = []
  for (let page = 1; ; page++) {
    const data = await api.get<{ items: { id: string; name: string }[]; total: number }>('/api/v1/subscriptions', { signal, params: { page, page_size: 200 } })
    if (!data || !Array.isArray(data.items) || !Number.isInteger(data.total) || data.total < 0) throw new Error('Invalid subscription candidates')
    result.push(...data.items.map(s => ({ id: s.id, name: s.name })))
    if (result.length >= data.total) return result
    if (!data.items.length) throw new Error('Incomplete subscription candidates')
  }
} })
function update(index: number, patch: Partial<FilterCondition>) { emit('update:modelValue', props.modelValue.map((c, i) => i === index ? { ...c, ...patch } : { ...c })) }
function field(index: number, value: string) { emit('update:modelValue', props.modelValue.map((c, i) => i === index ? newCondition(value as FilterField) : { ...c })) }
function probe(index: number, value: string) { update(index, { probe_kind: value as ProbeKind, ...(props.modelValue[index]?.field === 'platform_verdict' ? { platform: value === 'ai' ? 'openai' : 'netflix' } : {}) }) }
function remove(index: number) { keys.value.splice(index, 1); emit('update:modelValue', props.modelValue.filter((_, i) => i !== index).map(c => ({ ...c }))) }
function text(event: Event) { return (event.target as HTMLInputElement).value }
</script>
<template>
  <div class="filter-editor">
    <p class="muted">{{ t('groupDesk.filter.and') }}</p>
    <p v-if="modelValue.length === 0" class="muted">{{ t('groupDesk.filter.empty') }}</p>
    <fieldset v-for="(condition, index) in modelValue" :key="keys[index]" :disabled="disabled" class="condition">
      <legend>{{ t('groupDesk.filter.condition', { n: index + 1 }) }}</legend>
      <div class="condition-fields">
        <label>{{ t('groupDesk.filter.field') }}<select :value="condition.field" @change="field(index, text($event))"><option v-for="item in FILTER_FIELDS" :key="item" :value="item">{{ t(`groupDesk.fields.${item}`) }}</option></select></label>
        <label>{{ t('groupDesk.filter.operator') }}<select :value="condition.op" @change="update(index, { op: text($event) as FilterOp })"><option v-for="op in operators(condition.field)" :key="op" :value="op">{{ t(`groupDesk.operators.${op}`) }}</option></select></label>
        <label>{{ t('groupDesk.filter.value') }}
          <select v-if="choices(condition.field).length" :value="condition.value" @change="update(index, { value: text($event) })"><option v-if="!choices(condition.field).includes(condition.value)" :value="condition.value">{{ condition.value || t('groupDesk.choose') }}</option><option v-for="value in choices(condition.field)" :key="value" :value="value">{{ t(`groupDesk.values.${value}`, value) }}</option></select>
          <select v-else-if="condition.field === 'source_subscription_ids'" :value="condition.value" @change="update(index, { value: text($event) })"><option value="">{{ t('groupDesk.choose') }}</option><option v-if="condition.value && !sources.data.value?.some(s => s.id === condition.value)" :value="condition.value">{{ condition.value }}</option><option v-for="source in sources.data.value" :key="source.id" :value="source.id">{{ source.name || source.id }}</option></select>
          <input v-else :value="condition.value" :inputmode="condition.op === 'lte' ? 'numeric' : 'text'" :aria-invalid="!!validateCondition(condition)" @input="update(index, { value: text($event) })" />
        </label>
        <label v-if="condition.field === 'probe_verdict' || condition.field === 'platform_verdict'">{{ t('groupDesk.filter.probe') }}<select :value="condition.probe_kind" @change="probe(index, text($event))"><option v-for="kind in condition.field === 'platform_verdict' ? ['ai', 'streaming'] : PROBE_KINDS" :key="kind" :value="kind">{{ t(`groupDesk.probes.${kind}`) }}</option></select></label>
        <label v-if="condition.field === 'platform_verdict'">{{ t('groupDesk.filter.platform') }}<select :value="condition.platform" @change="update(index, { platform: text($event) })"><option v-for="platform in condition.probe_kind === 'streaming' ? PLATFORMS.streaming : PLATFORMS.ai" :key="platform" :value="platform">{{ platform }}</option></select></label>
      </div>
      <p v-if="validateCondition(condition)" class="field-error" role="status">{{ t(`groupDesk.filter.errors.${validateCondition(condition)}`) }}</p>
      <p v-if="condition.freshness_seconds !== undefined" class="muted">{{ t('groupDesk.filter.deprecatedFreshness') }}</p>
      <UiButton variant="quiet" :disabled="disabled" @click="remove(index)">{{ t('groupDesk.remove') }}</UiButton>
    </fieldset>
    <p v-if="needsSources && sources.isError.value" class="field-error">{{ t('groupDesk.candidatesFailed') }} <UiButton @click="sources.refetch()">{{ t('groupDesk.retry') }}</UiButton></p>
    <UiButton :disabled="disabled || modelValue.length >= Math.min(maxConditions, 32)" @click="emit('update:modelValue', [...modelValue.map(c => ({ ...c })), newCondition()])">{{ t('groupDesk.filter.add') }}</UiButton>
  </div>
</template>
<style scoped>
.filter-editor { display: grid; gap: 12px; min-width: 0; }
.condition { min-width: 0; margin: 0; padding: 12px; border: 1px solid var(--line); border-radius: var(--radius-control); display: grid; gap: 10px; }
.condition legend { color: var(--ink-muted); padding-inline: 6px; }
.condition-fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 180px), 1fr)); gap: 12px; }
.condition label { display: grid; gap: 4px; min-width: 0; }
.condition > .button { justify-self: start; }
</style>
