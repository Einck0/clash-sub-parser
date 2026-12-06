<script setup lang="ts">
import { computed } from 'vue'
import { XMarkIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../../locales/redesign'
import type { UseDnsDraftReturn } from './useDnsDraft'
import { displayDnsValue } from './dnsWorkspace'
import { probeDiagnosticField, probeDiagnosticMessage } from './dnsProbe'

const props = defineProps<{ state: UseDnsDraftReturn }>()
defineEmits<{ (e: 'dismiss'): void }>()
const { settings, draftChanges, previewYaml, previewProbe, isPreviewStale } = props.state
const previewLimited = computed(() => !isPreviewStale.value && ['invalid', 'unsupported', 'unavailable'].includes(previewProbe.value?.state || ''))
const previewDiagnostics = computed(() => previewLimited.value ? previewProbe.value?.diagnostics?.slice(0, 64) || [] : [])
</script>

<template>
  <aside class="min-w-0 space-y-4" :aria-label="uiText('草稿审阅', 'Draft review')" data-testid="dns-draft-review">
    <section class="csp-section space-y-3">
      <h2 class="csp-section-title">{{ uiText('保存与读回', 'Save & read back') }}</h2>
      <p class="text-sm text-base-content/70">{{ uiText('校验不写入服务器。保存使用当前读取版本；只有重新读取并核对成功后才确认保存结果。', 'Validation does not write to the server. Saving uses the version you read; a matching server readback confirms the result.') }}</p>
      <details v-if="settings" class="text-xs text-base-content/65" data-testid="dns-server-baseline">
        <summary class="cursor-pointer">{{ uiText('服务器副本信息', 'Server copy details') }}</summary>
        <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-2 pt-3">
          <dt>{{ uiText('读取版本', 'Read revision') }}</dt><dd class="font-mono break-all">{{ settings.revision }}</dd>
          <dt>{{ uiText('来源', 'Source') }}</dt><dd>{{ settings.source === 'default' ? uiText('默认配置', 'Defaults') : uiText('已保存配置', 'Saved configuration') }}</dd>
        </dl>
      </details>
    </section>
    <details v-if="draftChanges.length" class="csp-section" data-testid="dns-draft-changes" tabindex="-1">
      <summary class="cursor-pointer text-sm font-medium">{{ uiText(`查看 ${draftChanges.length} 项未保存变更`, `Review ${draftChanges.length} unsaved changes`) }}</summary>
      <div class="space-y-4 pt-3">
        <article v-for="change in draftChanges" :key="change.key" :data-testid="`dns-change-${change.key}`" class="space-y-2 min-w-0">
          <h3 class="font-semibold text-sm break-all">{{ change.key }}</h3>
          <div class="grid grid-cols-1 gap-2 text-xs">
            <div><h4 class="text-base-content/65 mb-1">{{ uiText('原配置', 'Original') }}</h4><pre class="csp-code-preview">{{ displayDnsValue(change.base) }}</pre></div>
            <div><h4 class="text-base-content/65 mb-1">{{ uiText('当前草稿', 'Current draft') }}</h4><pre class="csp-code-preview">{{ displayDnsValue(change.local) }}</pre></div>
          </div>
        </article>
      </div>
    </details>
    <section v-if="previewYaml" class="csp-section space-y-3" data-testid="dns-preview-section" tabindex="-1">
      <header class="flex flex-wrap justify-between gap-2">
        <h2 class="text-sm font-semibold">{{ uiText('校验与导出预览', 'Validation & export preview') }}</h2>
        <button type="button" class="btn btn-ghost btn-xs" :aria-label="uiText('关闭预览', 'Close preview')" data-testid="dns-close-preview" @click="$emit('dismiss')"><XMarkIcon class="w-4 h-4" /></button>
      </header>
      <p data-testid="dns-preview-state" class="text-sm" :class="isPreviewStale ? 'text-warning' : 'text-base-content/70'">
        <span v-if="isPreviewStale" data-testid="dns-preview-status-stale">{{ uiText('内容已修改，请重新校验。此预览尚未保存。', 'Changed since validation. Validate again; this preview is not saved.') }}</span>
        <span v-else data-testid="dns-preview-status-current">{{ uiText('配置校验完成，尚未保存。', 'Configuration validated, not saved.') }}</span>
      </p>
      <pre class="csp-code-preview max-h-96" data-testid="dns-preview-yaml" tabindex="0">{{ previewYaml }}</pre>
      <p class="text-xs text-base-content/65">{{ uiText('这是服务端规范化草稿，不代表 DNS 连通性或已发布客户端内容。', 'This is a server-normalized draft, not a DNS connectivity test or a published client artifact.') }}</p>
      <p v-if="previewLimited" data-testid="dns-preview-limitation" class="text-sm text-warning">{{ uiText('当前无法用于检测，仍可保存和导出。', 'Not usable for checks; you can still save and export.') }}</p>
      <ul v-if="previewDiagnostics.length" data-testid="dns-preview-diagnostics" class="text-sm space-y-1 list-disc pl-4"><li v-for="(diagnostic, index) in previewDiagnostics" :key="index" class="break-words [overflow-wrap:anywhere]">{{ probeDiagnosticField(diagnostic.field) }}: {{ probeDiagnosticMessage(diagnostic.code) }}</li></ul>
    </section>
  </aside>
</template>
