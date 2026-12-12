<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ArrowPathIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import type { ProbeKind, ProbeSchedule } from '../probes/probeTypes'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import SettingsSaveStatus from './SettingsSaveStatus.vue'
import { useServerSettings } from './useServerSettings'

const ALL_KINDS: readonly { id: ProbeKind; labelKey: string }[] = [
  { id: 'baseline', labelKey: 'settings.probeKindBaseline' },
  { id: 'geo', labelKey: 'settings.probeKindGeo' },
  { id: 'streaming', labelKey: 'settings.probeKindStreaming' },
  { id: 'ai', labelKey: 'settings.probeKindAI' },
  { id: 'speed', labelKey: 'settings.probeKindSpeed' },
  { id: 'ip_risk', labelKey: 'settings.probeKindIPRisk' },
] as const

const savedSchedule = ref<ProbeSchedule | null>(null)
const enabled = ref(false)
const intervalSeconds = ref<Record<ProbeKind, number>>(Object.fromEntries(ALL_KINDS.map(item => [item.id, 86400])) as Record<ProbeKind, number>)
const selectedKinds = ref<ProbeKind[]>(['baseline'])
const state = useServerSettings<ProbeSchedule>({
  section: 'probe',
  read: () => api.get<ProbeSchedule>('/api/v1/probes/schedule'),
  apply: value => {
    const intervals = value?.kind_intervals_seconds
    if (!value || typeof value.enabled !== 'boolean' || !intervals || Object.keys(intervals).length !== ALL_KINDS.length ||
      ALL_KINDS.some(item => !Number.isInteger(intervals[item.id]) || intervals[item.id] < 60 || intervals[item.id] > 604800) ||
      !Array.isArray(value.kinds) || !value.kinds.length ||
      new Set(value.kinds).size !== value.kinds.length || value.kinds.some(kind => !ALL_KINDS.some(item => item.id === kind))) {
      throw new Error(uiText('服务端返回的巡检配置无效', 'The server returned invalid probe schedule settings.'))
    }
    enabled.value = value.enabled
    intervalSeconds.value = { ...intervals }
    selectedKinds.value = [...value.kinds]
    savedSchedule.value = { ...value, kind_intervals_seconds: { ...intervals }, kinds: [...value.kinds] }
  },
  snapshot: () => ({ enabled: enabled.value, seconds: intervalSeconds.value, kinds: selectedKinds.value }),
})
const { loading, saving, loaded, readFailed, error: errorMessage } = state
const fetchSchedule = state.load

function toggleKind(kind: ProbeKind, event: Event) {
  const current = new Set(selectedKinds.value)
  if (current.has(kind)) {
    if (current.size <= 1) {
      const checkbox = event.target as HTMLInputElement
      checkbox.checked = true
      errorMessage.value = uiText('必须至少保留一个检测项目', 'Keep at least one probe kind selected.')
      return
    }
    current.delete(kind)
  } else {
    current.add(kind)
  }
  selectedKinds.value = Array.from(current)
  errorMessage.value = ''
}

async function saveSchedule() {
  if (ALL_KINDS.some(item => {
    const sec = intervalSeconds.value[item.id]
    return !Number.isInteger(sec) || sec < 60 || sec > 604800
  })) {
    errorMessage.value = t('settings.probeCycleInvalid')
    toastStore.push({ message: errorMessage.value, tone: 'error' })
    return
  }

  if (selectedKinds.value.length === 0) {
    errorMessage.value = uiText('必须至少选择一个检测项目', 'Select at least one probe kind.')
    toastStore.push({ message: errorMessage.value, tone: 'error' })
    return
  }

  if (await state.save(() => api.put<ProbeSchedule>('/api/v1/probes/schedule', {
    enabled: enabled.value,
    kind_intervals_seconds: { ...intervalSeconds.value },
    kinds: [...selectedKinds.value],
  }))) {
    toastStore.push({ message: t('settings.probeScheduleSaved'), tone: 'success' })
  }
}

onMounted(() => {
  void fetchSchedule()
})
</script>

<template>
  <div class="space-y-4" data-testid="probe-schedule-settings">
    <p v-if="loading && !loaded" role="status" class="text-xs text-base-content/60">{{ t('common.loading') }}</p>
    <SettingsSaveStatus :loaded="loaded" :dirty="state.dirty.value" :saving="saving" :loading="loading" :read-failed="readFailed" />
    <p v-if="savedSchedule" class="text-xs text-[var(--csp-text-muted)] break-words" data-testid="saved-probe-schedule">
      {{ uiText('服务端已保存', 'Saved on server') }}: {{ savedSchedule.enabled ? uiText('启用', 'enabled') : uiText('停用', 'disabled') }} · {{ uiText('下次到期', 'next due') }}: {{ savedSchedule.next_due_at ? new Date(savedSchedule.next_due_at).toLocaleString() : uiText('未安排', 'not scheduled') }}
    </p>
    <p class="text-xs text-base-content/70">{{ uiText('保存后按此计划巡检。单次检测与检测结果请前往节点页。', 'Save to apply this schedule. Run individual checks and review results on the Nodes page.') }}</p>
    <form v-if="loaded" novalidate @submit.prevent="saveSchedule">
    <fieldset :disabled="loading || saving || readFailed" class="space-y-4 min-w-0">
    <div class="flex items-start justify-between gap-4 py-3 border-y border-[var(--csp-border)]">
      <div class="space-y-0.5">
        <label class="text-xs sm:text-sm font-semibold flex items-center gap-1.5 cursor-pointer" for="probe-schedule-toggle">
          <span>{{ t('settings.probeAutoSwitch') }}</span>
          <span
            class="badge badge-xs"
            :class="enabled ? 'badge-success' : 'badge-ghost'"
          >
            {{ enabled ? uiText('草稿：启用', 'Draft: enabled') : uiText('草稿：停用', 'Draft: disabled') }}
          </span>
        </label>
        <p class="text-xs text-base-content/60 leading-relaxed max-w-xl">
          {{ t('settings.probeAutoSwitchHint') }}
        </p>
      </div>

      <input
        id="probe-schedule-toggle"
        v-model="enabled"
        type="checkbox"
        data-testid="probe-schedule-toggle"
        class="toggle toggle-primary toggle-sm sm:toggle-md shrink-0"
        :disabled="loading || saving"
      />
    </div>

    <div class="space-y-3">
      <h3 class="text-sm font-semibold">{{ t('settings.probeCycleTitle') }}</h3>
      <p id="probe-cycle-help" class="text-xs text-base-content/70">{{ t('settings.probeCycleHint') }}</p>
      <div class="csp-data-surface overflow-hidden">
      <div v-for="item in ALL_KINDS" :key="item.id" class="csp-ledger-row flex flex-wrap items-center justify-between gap-3 px-4 py-3">
        <label class="flex items-center gap-3 cursor-pointer text-sm" :for="`probe-kind-${item.id}`">
          <input
            :id="`probe-kind-${item.id}`"
            type="checkbox"
            :checked="selectedKinds.includes(item.id)"
            :data-testid="`probe-kind-checkbox-${item.id}`"
            class="checkbox checkbox-primary checkbox-sm"
            @change="toggleKind(item.id, $event)"
          />
          <span>{{ t(item.labelKey) }}</span>
        </label>
        <div class="flex items-center gap-2">
          <label :for="`probe-cycle-${item.id}`" class="sr-only">{{ t(item.labelKey) }} · {{ t('settings.probeCycleSeconds') }}</label>
          <input
            :id="`probe-cycle-${item.id}`"
            v-model.number="intervalSeconds[item.id]"
            :data-testid="`probe-cycle-${item.id}`"
            aria-describedby="probe-cycle-help"
            type="number"
            min="60"
            max="604800"
            step="1"
            class="input input-sm font-mono text-xs w-28"
          />
          <span class="text-xs text-base-content/70">{{ t('settings.probeCycleSeconds') }}</span>
        </div>
      </div>
      </div>
    </div>

    <!-- Action Bar & Visible Error -->
    <div class="flex flex-wrap items-center gap-2 border-t border-[var(--csp-border)] pt-3">
        <button
          type="submit"
          data-testid="save-probe-schedule-btn"
          class="btn btn-primary btn-sm text-xs font-semibold gap-1.5"
          :disabled="loading || saving"
        >
          <span v-if="saving" class="loading loading-spinner loading-xs" />
          <span>{{ t('settings.saveProbeSchedule') }}</span>
        </button>

        <button
          type="button"
          class="btn csp-btn-subtle btn-sm gap-2"
          :title="t('common.refresh')"
          :aria-label="t('common.refresh')"
          :disabled="loading || saving"
          @click="fetchSchedule"
        >
          <ArrowPathIcon class="w-4 h-4" aria-hidden="true" :class="{ 'animate-spin': loading }" />
          <span>{{ uiText('重新读取', 'Reload') }}</span>
        </button>
    </div>
    </fieldset>
    </form>
    <div v-if="errorMessage" role="alert" class="text-xs text-error flex flex-wrap items-center gap-2" data-testid="probe-schedule-error">
      <ExclamationTriangleIcon class="w-4 h-4 shrink-0" />
      <span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(errorMessage) }}</span>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || saving" @click="fetchSchedule">{{ t('common.retry') }}</button>
    </div>
  </div>
</template>
