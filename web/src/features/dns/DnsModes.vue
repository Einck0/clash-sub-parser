<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/locale'
import { format, type Value } from './document'
import { isOption, modes, modeKey, resolution, resolutionKey } from './filter'

const props = defineProps<{ enhanced?: Value; mode?: Value; enabled: boolean; locked: boolean; hasEntries: boolean }>()
const emit = defineEmits<{ choose: [key: string, value?: string]; yaml: [] }>()
function step(event: KeyboardEvent, index: number) {
  if (props.locked || (event.key !== 'ArrowRight' && event.key !== 'ArrowLeft')) return
  const group = (event.currentTarget as HTMLElement).parentElement
  if (!group) return
  event.preventDefault()
  const buttons = group.querySelectorAll('button')
  const direction = event.key === 'ArrowRight' ? 1 : -1
  const next = buttons[(index + direction + buttons.length) % buttons.length]
  next.focus()
  next.click()
}

const choices = computed(() => [
  { key: resolutionKey, title: t('解析模式', 'Resolution mode'), value: props.enhanced, options: resolution, labels: resolution },
  { key: modeKey, title: t('Fake-IP 过滤模式', 'Fake-IP filter mode'), value: props.mode, options: modes,
    labels: [t('黑名单', 'Blacklist'), t('白名单', 'Whitelist'), t('规则 rule', 'Rule')] },
])
</script>

<template>
  <div class="mode-grid">
    <div v-for="field in choices" :id="`dns-${field.key}`" :key="field.key" class="mode" tabindex="-1">
      <div class="mode-head">
        <strong :id="`label-${field.key}`">{{ field.title }}</strong>
        <code>{{ field.key }}</code>
      </div>
      <div class="segments" role="group" :aria-labelledby="`label-${field.key}`" :style="{ '--count': field.options.length, '--position': field.options.indexOf(String(field.value)) }">
        <span v-if="isOption(field.value, field.options)" aria-hidden="true" />
        <button v-for="(option, i) in field.options" :key="option" :data-mode="option" :aria-pressed="field.value === option" :disabled="locked" @keydown="step($event, i)" @click="emit('choose', field.key, option)">{{ field.labels[i] }}</button>
      </div>
      <div v-if="field.value === undefined" class="muted">{{ t('未指定 · Mihomo 默认', 'Unspecified · Mihomo default') }} {{ field.options[0] }}</div>
      <div v-else-if="!isOption(field.value, field.options)" class="warning">
        {{ field.key === resolutionKey && field.value === 'rule' ? t('enhanced-mode 不允许 rule，请使用过滤模式。', 'rule is invalid here. Use the filter mode instead.') : t('无法识别，已保留原值：', 'Unrecognized value preserved:') }}
        <code>{{ format(field.value) }}</code>
        <button class="ghost" @click="emit('yaml')">{{ t('前往 YAML 修正', 'Fix in YAML') }}</button>
      </div>
      <div v-else class="current">
        <code>{{ field.value }}</code>
        <button class="ghost" :disabled="locked" :aria-label="`${t('移除', 'Remove')} ${field.key}`" @click="emit('choose', field.key)">{{ t('移除字段', 'Unset') }}</button>
      </div>
    </div>
  </div>
  <div class="context muted">
    <p v-if="!enabled || enhanced !== 'fake-ip'">{{ t('当前未启用 Fake-IP。可以预先编辑过滤条目，切换过滤模式不会开启 DNS 或更改解析模式。', 'Fake-IP is not active. Prepare filters without enabling DNS or changing resolution mode.') }}</p>
    <p v-if="hasEntries">{{ t('切换模式会保留所有条目和顺序，不会转换格式。', 'Switching modes keeps entries in order without converting their syntax.') }}</p>
  </div>
</template>

<style scoped>
.mode-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,21rem),1fr)); gap:16px 32px }
.mode { display:grid; align-content:start; gap:8px; min-width:0 }
.mode-head, .current { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:4px 12px }
.mode-head strong { font-size:1.0625rem; font-weight:650 }
.mode-head code { color:var(--muted) }
.current code { color:var(--accent) }
.current button { padding-inline:4px }
.segments { position:relative; isolation:isolate; display:grid; grid-template-columns:repeat(var(--count),minmax(0,1fr)); border:4px solid var(--bg); background:var(--bg); border-radius:12px }
.segments span { position:absolute; inset:0 auto 0 0; width:calc(100% / var(--count)); transform:translateX(calc(var(--position) * 100%)); border-radius:9px; background:var(--action); transition:transform var(--motion-enter) var(--ease-out); pointer-events:none }
.segments button[data-mode] { position:relative; background:transparent; box-shadow:none; border:none; min-height:44px; padding:6px; font-weight:600; color:var(--muted) }
.segments button[data-mode]:hover:not(:disabled,[aria-pressed=true]) { background:var(--hover); color:var(--text) }
.segments button[data-mode][aria-pressed=true] { color:var(--on-action); font-weight:700 }
.context { display:grid; gap:4px }
.context:empty { display:none }
.warning { color:var(--warning) }
@media (prefers-reduced-motion:reduce) { .segments span { transition:none } }
</style>
