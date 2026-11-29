<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ArrowPathIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import type { ProbeKind, ProbeSchedule } from '../probes/probeTypes'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import ReadReceipt from '../../composables/ReadReceipt.vue'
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
const intervalSeconds = ref(3600)
const selectedKinds = ref<ProbeKind[]>(['baseline'])
const state = useServerSettings<ProbeSchedule>({
  read: () => api.get<ProbeSchedule>('/api/v1/probes/schedule'),
  apply: value => {
    if (!value || typeof value.enabled !== 'boolean' || !Number.isInteger(value.interval_seconds) ||
      value.interval_seconds < 60 || value.interval_seconds > 604800 || !Array.isArray(value.kinds) ||
      !value.kinds.length || value.kinds.some(kind => !ALL_KINDS.some(item => item.id === kind))) {
      throw new Error(uiText('服务端返回的巡检配置无效', 'The server returned invalid probe schedule settings.'))
    }
    enabled.value = value.enabled
    intervalSeconds.value = value.interval_seconds
    selectedKinds.value = [...value.kinds]
    savedSchedule.value = { ...value, kinds: [...value.kinds] }
  },
  snapshot: () => ({ enabled: enabled.value, seconds: intervalSeconds.value, kinds: selectedKinds.value }),
})
const { loading, saving, loaded, readFailed, lastSyncedAt, error: errorMessage } = state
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
  const sec = Number(intervalSeconds.value)
  if (!Number.isInteger(sec) || sec < 60 || sec > 604800) {
    errorMessage.value = uiText('默认检测周期必须在 60 到 604800 秒之间，且为整数', 'Probe interval must be an integer from 60 to 604800 seconds.')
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
    interval_seconds: sec,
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
    <ReadReceipt :at="lastSyncedAt" :busy="loading" :failed="readFailed" :label="uiText('服务端巡检配置', 'Server schedule settings')" />
    <p v-if="savedSchedule" class="text-sm text-base-content/70 break-words" data-testid="saved-probe-schedule">
      {{ uiText('服务端已保存', 'Saved on server') }}: {{ savedSchedule.enabled ? uiText('启用', 'enabled') : uiText('停用', 'disabled') }} · {{ uiText('代次', 'generation') }} {{ savedSchedule.generation }} · {{ uiText('下次到期', 'next due') }}: {{ savedSchedule.next_due_at ? new Date(savedSchedule.next_due_at).toLocaleString() : uiText('未安排', 'not scheduled') }}
    </p>
    <p class="text-xs text-base-content/70">{{ uiText('下方开关是草稿；保存后才改变调度。检查到期任务在节点页，不等同于检测全部节点。', 'The controls below edit a draft; scheduling changes only after save. Check due work on the Nodes page; it is not a full-inventory probe.') }}</p>
    <fieldset v-if="loaded" :disabled="loading || saving || readFailed" class="space-y-4 min-w-0">
    <!-- Auto Patrol Master Switch -->
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 p-3.5 rounded-xl bg-base-100/70 border border-base-300">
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
        <p class="text-[11px] text-base-content/60 leading-relaxed max-w-xl">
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

    <!-- Default Interval & Kind Selection Grid -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <!-- Default Interval -->
      <div class="space-y-2 p-3.5 rounded-xl bg-base-100/70 border border-base-300">
        <label for="probe-schedule-interval-input" class="text-xs sm:text-sm font-semibold block">
          {{ t('settings.probeDefaultInterval') }}
        </label>
        <p class="text-[11px] text-base-content/60">
          {{ t('settings.probeDefaultIntervalHint') }}
        </p>
        <div class="flex items-center gap-2 pt-1">
          <input
            id="probe-schedule-interval-input"
            v-model.number="intervalSeconds"
            type="number"
            min="60"
            max="604800"
            data-testid="probe-schedule-interval-input"
            class="input input-sm font-mono text-xs w-full max-w-xs"
            placeholder="3600"
            :disabled="loading || saving"
          />
          <span class="text-xs font-mono text-base-content/60 shrink-0">
            ≈ {{ Math.round(intervalSeconds / 60) }} {{ uiText('分钟', 'min') }}
          </span>
        </div>
      </div>

      <!-- Kinds Selection -->
      <div class="space-y-2 p-3.5 rounded-xl bg-base-100/70 border border-base-300">
        <label class="text-xs sm:text-sm font-semibold block">
          {{ t('settings.probeKinds') }}
        </label>
        <p class="text-[11px] text-base-content/60">
          {{ uiText('勾选系统自动巡检时需要执行的能力观测维度：', 'Choose the capabilities to check during automatic patrols:') }}
        </p>
        <div class="grid grid-cols-2 gap-2 pt-1">
          <label
            v-for="item in ALL_KINDS"
            :key="item.id"
            class="flex items-center gap-2 cursor-pointer text-xs"
          >
            <input
              type="checkbox"
              :checked="selectedKinds.includes(item.id)"
              :data-testid="`probe-kind-checkbox-${item.id}`"
              class="checkbox checkbox-primary checkbox-xs"
              :disabled="loading || saving"
              @change="toggleKind(item.id, $event)"
            />
            <span class="truncate">{{ t(item.labelKey) }}</span>
          </label>
        </div>
      </div>
    </div>

    <!-- Action Bar & Visible Error -->
    <div class="flex flex-wrap items-center justify-between gap-3 pt-1">
      <div class="flex items-center gap-2">
        <button
          type="button"
          data-testid="save-probe-schedule-btn"
          class="btn btn-primary btn-sm text-xs font-semibold gap-1.5"
          :disabled="loading || saving"
          @click="saveSchedule"
        >
          <span v-if="saving" class="loading loading-spinner loading-xs" />
          <span>{{ t('settings.saveProbeSchedule') }}</span>
        </button>

        <button
          type="button"
          class="btn btn-ghost btn-sm btn-square"
          :title="t('common.refresh')"
          :disabled="loading || saving"
          @click="fetchSchedule"
        >
          <ArrowPathIcon class="w-4 h-4" :class="{ 'animate-spin': loading }" />
        </button>
      </div>
    </div>
    </fieldset>
    <div v-if="errorMessage" role="alert" class="text-xs text-error flex flex-wrap items-center gap-2" data-testid="probe-schedule-error">
      <ExclamationTriangleIcon class="w-4 h-4 shrink-0" />
      <span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ displayText(errorMessage) }}</span>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || saving" @click="fetchSchedule">{{ t('common.retry') }}</button>
    </div>
  </div>
</template>
