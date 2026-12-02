<script setup lang="ts">
import { uiText } from '../../locales/redesign'
import { displayDnsValue, type DnsChange, type DnsChoice } from './dnsWorkspace'

defineProps<{
  baseRevision: number
  serverRevision?: number
  changes: DnsChange[]
  choices: Record<string, DnsChoice>
  unresolved: number
  localError: string
  blockedInputs: boolean
  busy: boolean
  comparing: boolean
  rebasing: boolean
  canRebase: boolean
}>()

defineEmits<{
  (e: 'compare'): void
  (e: 'choose', key: string, choice: DnsChoice): void
  (e: 'rebase'): void
}>()
</script>

<template>
  <section class="rounded-xl border border-warning/50 bg-base-100 p-4 sm:p-5 space-y-4 min-w-0" data-testid="dns-conflict-panel" aria-labelledby="dns-conflict-heading">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0 flex-1 basis-56">
        <h2 id="dns-conflict-heading" tabindex="-1" class="text-base font-semibold">{{ uiText('比较与恢复草稿', 'Compare and recover draft') }}</h2>
        <p class="text-sm text-base-content/70 mt-1">{{ uiText('服务器副本不会替换草稿。不同字段自动保留双方改动；同一字段双改时由你决定。嵌套对象和列表按整项选择，不拼接未知结构。', 'Reading the server copy never replaces your draft. Independent changes are kept from both sides; choose a side when both changed the same key. Nested objects and lists are selected as a whole.') }}</p>
      </div>
      <button type="button" class="btn btn-sm btn-outline h-auto min-h-8 whitespace-normal" :disabled="busy" data-testid="dns-compare-server" @click="$emit('compare')">
        {{ comparing ? uiText('读取中…', 'Reading…') : serverRevision !== undefined ? uiText('更新服务器副本', 'Refresh server copy') : uiText('读取服务器副本', 'Read server copy') }}
      </button>
    </div>
    <p class="text-xs text-base-content/65" data-testid="dns-compare-revisions">{{ serverRevision === undefined ? uiText('先读取已保存配置，再比较你的修改。', 'Read the saved configuration to compare your changes.') : uiText('已取得服务器副本；下方选择不会立即保存。', 'Server copy loaded. Choices below are not saved automatically.') }}</p>
    <p v-if="localError || blockedInputs" role="status" class="text-sm text-warning break-words [overflow-wrap:anywhere]" data-testid="dns-merge-input-warning">
      {{ localError || uiText('请先处理待添加条目与字段格式错误，再确认合并。这些本地输入不会被舍弃。', 'Resolve pending entries and field errors before merging. These local inputs will not be discarded.') }}
    </p>
    <template v-if="serverRevision !== undefined && !localError">
      <p v-if="!changes.length" class="text-sm">{{ uiText('内容一致。确认后可继续编辑与保存。', 'Contents match. Confirm to continue editing and saving.') }}</p>
      <article v-for="change in changes" :key="change.key" class="border border-base-300 rounded-lg p-3 space-y-3 min-w-0" :data-testid="`dns-conflict-key-${change.key}`">
        <header class="flex flex-wrap items-center gap-2">
          <code class="text-sm font-semibold break-all">{{ change.key }}</code>
          <span class="text-xs" :class="change.kind === 'conflict' ? 'text-warning' : 'text-base-content/70'">
            {{ change.kind === 'conflict' ? uiText('双方修改 · 需要选择', 'Both changed · choose a side') : change.kind === 'local' ? uiText('保留本地改动', 'Keep local change') : change.kind === 'server' ? uiText('保留服务器改动', 'Keep server change') : uiText('双方改为相同值', 'Both changed to the same value') }}
          </span>
        </header>
        <div class="grid grid-cols-1 lg:grid-cols-3 gap-3 min-w-0">
          <div v-for="side in (['base', 'local', 'server'] as const)" :key="side" class="min-w-0">
            <h3 class="text-xs font-medium mb-1">{{ side === 'base' ? uiText('基线', 'Base') : side === 'local' ? uiText('本地草稿', 'Local draft') : uiText('服务器副本', 'Server copy') }}</h3>
            <pre class="p-2 bg-base-200 rounded text-xs font-mono whitespace-pre-wrap break-words [overflow-wrap:anywhere] max-h-60 overflow-y-auto" tabindex="0">{{ displayDnsValue(change[side]) }}</pre>
          </div>
        </div>
        <fieldset v-if="change.kind === 'conflict'" class="flex flex-wrap gap-x-5 gap-y-2" :disabled="busy">
          <legend class="sr-only">{{ uiText('选择 ' + change.key + ' 的值', 'Choose a value for ' + change.key) }}</legend>
          <label v-for="side in (['local', 'server'] as const)" :key="side" class="flex items-center gap-2 text-sm min-h-9 cursor-pointer">
            <input type="radio" class="radio radio-sm radio-primary" :name="`dns-conflict-${change.key}`" :value="side" :checked="choices[change.key] === side" :data-testid="`dns-choose-${side}-${change.key}`" @change="$emit('choose', change.key, side)" />
            {{ side === 'local' ? uiText('使用本地', 'Use local') : uiText('使用服务器', 'Use server') }}
          </label>
        </fieldset>
      </article>
      <footer class="space-y-2">
        <p role="status" class="text-sm" data-testid="dns-merge-status">{{ unresolved ? uiText(`还有 ${unresolved} 项需要选择`, `${unresolved} keys still need a choice`) : uiText('冲突选择完成；确认仅生成新草稿，不写入服务器。', 'Choices complete. Confirm creates a new draft; it does not write to the server.') }}</p>
        <button type="button" class="btn btn-primary btn-sm h-auto min-h-9 whitespace-normal" :disabled="busy || !canRebase" data-testid="dns-apply-merge" @click="$emit('rebase')">
          {{ rebasing ? uiText('正在校验合并…', 'Validating merge…') : uiText('确认合并为新草稿', 'Confirm merged draft') }}
        </button>
      </footer>
    </template>
  </section>
</template>
