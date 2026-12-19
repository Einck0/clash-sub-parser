<script setup lang="ts">
import { computed, inject, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { matchedRouteKey, onBeforeRouteLeave } from 'vue-router'
import { EyeIcon, EyeSlashIcon, PlusIcon, TrashIcon } from '@heroicons/vue/24/outline'
import { api, ApiError } from '../../api/client'
import { generateUUID } from '../../utils/uuid'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { useAuth } from '../auth/useAuth'
import DrawerCard from '../../ui/DrawerCard.vue'
import { uiText } from '../../locales/redesign'
import { createManualSubscription, type ManualSubscriptionDraft } from './useSubscriptions'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'created'): void
}>()
const emptyNode = () => ({ name: '', server: '', port: '' as number | '', username: '', password: '' })
const draft = ref<ManualSubscriptionDraft>({ name: '', enabled: true, nodes: [emptyNode()] })
const busy = ref(false)
const error = ref('')
const errorField = ref('')
const showPasswords = ref(false)
const unknown = ref(false)
const root = ref<HTMLFormElement | null>(null)
const auth = useAuth()
let session = 0
let key = ''
let submitted: ManualSubscriptionDraft | undefined
const dirty = computed(() => props.modelValue && (!!draft.value.name || !draft.value.enabled || draft.value.nodes.some(n => Object.values(n).some(v => !!v))))
const guard = useUnsavedChanges(dirty)
const route = inject(matchedRouteKey, null)
if (route?.value) onBeforeRouteLeave(() => !busy.value)

function clear() {
  session++
  submitted?.nodes.forEach(n => { n.username = ''; n.password = '' })
  draft.value.nodes.forEach(n => { n.username = ''; n.password = '' })
  submitted = undefined
  key = ''
  unknown.value = false
  busy.value = false
  draft.value = { name: '', enabled: true, nodes: [emptyNode()] }
  error.value = ''
  errorField.value = ''
  showPasswords.value = false
}
function close() {
  if (busy.value || !guard.confirmDiscard()) return
  clear()
  emit('update:modelValue', false)
}
watch(() => [auth.state.value, auth.status.value?.subject], () => { clear(); emit('update:modelValue', false) })
watch(() => props.modelValue, open => { if (!open) clear() })
onBeforeUnmount(clear)
function remove(i: number) {
  if (draft.value.nodes.length <= 1) return
  draft.value.nodes[i].username = ''
  draft.value.nodes[i].password = ''
  draft.value.nodes.splice(i, 1)
}
const invalid = (i: number, field: string) => errorField.value === `nodes.${i + 1}.${field}`
async function focusError(epoch: number) {
  await nextTick()
  if (epoch !== session || !props.modelValue) return
  root.value?.querySelector<HTMLInputElement>('[aria-invalid="true"]')?.focus()
}
async function submit() {
  if (busy.value || unknown.value) return
  error.value = ''
  errorField.value = ''
  busy.value = true
  const epoch = session
  try {
    if (!submitted) {
      submitted = JSON.parse(JSON.stringify(draft.value)) as ManualSubscriptionDraft
      submitted.name = submitted.name.trim()
      submitted.nodes.forEach(n => { n.name = n.name.trim() })
      key = generateUUID()
    }
    const result = await createManualSubscription(submitted, key)
    if (epoch !== session) return
    if (!result?.id || result.source_kind !== 'manual' || result.imported_count !== submitted.nodes.length) throw new Error('Unconfirmed response')
    clear()
    emit('update:modelValue', false)
    emit('created')
  } catch (cause) {
    if (epoch !== session) return
    if (cause instanceof ApiError && cause.status < 500) {
      error.value = cause.message
      const details = cause.details as { field?: unknown } | undefined
      errorField.value = typeof details?.field === 'string' ? details.field : ''
      submitted?.nodes.forEach(n => { n.username = ''; n.password = '' })
      submitted = undefined
      key = ''
    } else {
      unknown.value = true
      error.value = uiText('结果尚未确认。先读取订阅列表，再使用同一请求键核对；不会重复导入。', 'Result unconfirmed. Read the subscription list first, then reconcile with the same request key; import will not be repeated.')
    }
  } finally {
    if (epoch === session) {
      // Disabled fieldsets cannot focus their inputs. Render the unlocked
      // rejected draft before moving focus to its safe error field.
      busy.value = false
      if (errorField.value) await focusError(epoch)
    }
  }
}
async function reconcile() {
  if (busy.value || !unknown.value) return
  busy.value = true
  const epoch = session
  try {
    await api.get('/api/v1/subscriptions', { params: { search_text: submitted?.name } })
    if (epoch !== session) return
    unknown.value = false
    busy.value = false
    await submit()
  } catch {
    if (epoch === session) error.value = uiText('读取列表失败，结果仍未确认，请重试核对。', 'Could not read the list; result remains unconfirmed. Retry reconciliation.')
  } finally {
    if (epoch === session) busy.value = false
  }
}
</script>

<template>
  <DrawerCard :model-value="modelValue" :title="uiText('手动 HTTP 订阅', 'Manual HTTP subscription')" width-class="max-w-3xl" @update:model-value="value => !value && close()">
    <form id="manual-subscription-form" ref="root" novalidate @submit.prevent="submit">
      <fieldset :disabled="busy || unknown" class="space-y-4 min-w-0" :aria-busy="busy">
        <p class="text-xs text-base-content/70">{{ uiText('普通 HTTP 代理；导入不开网络，周期探测默认关闭。凭据仅保存在连接配置中。', 'Ordinary HTTP proxies; import makes no network requests and periodic probing is disabled initially. Credentials are stored only in connection configuration.') }}</p>
        <div class="grid sm:grid-cols-[1fr_auto] gap-3 items-end">
          <label class="form-control"><span class="label-text">{{ uiText('订阅名称', 'Subscription name') }}</span><input v-model="draft.name" class="input input-sm" autocomplete="off" required :aria-invalid="errorField === 'name'" data-testid="manual-sub-name"></label>
          <label class="label gap-2 cursor-pointer"><span>{{ uiText('启用', 'Enabled') }}</span><input v-model="draft.enabled" type="checkbox" class="toggle toggle-sm"></label>
        </div>
        <div v-for="(node, i) in draft.nodes" :key="i" class="rounded-lg border border-base-300 p-3 space-y-2" data-testid="manual-node-row">
          <div class="flex justify-between items-center"><strong class="text-xs">{{ uiText(`节点 ${i + 1}`, `Node ${i + 1}`) }}</strong><button type="button" class="btn btn-ghost btn-xs" :disabled="draft.nodes.length === 1" @click="remove(i)"><TrashIcon class="size-4" />{{ uiText('删除', 'Remove') }}</button></div>
          <div class="grid sm:grid-cols-2 lg:grid-cols-[1fr_1fr_7rem_1fr_1fr] gap-2">
            <label><span class="label-text text-xs">{{ uiText('节点名称', 'Node name') }}</span><input v-model="node.name" class="input input-sm w-full" autocomplete="off" required :aria-invalid="invalid(i, 'name')"></label>
            <label><span class="label-text text-xs">{{ uiText('主机', 'Host') }}</span><input v-model="node.server" class="input input-sm w-full font-mono" autocomplete="off" spellcheck="false" required placeholder="proxy.example.invalid" :aria-invalid="invalid(i, 'server')"></label>
            <label><span class="label-text text-xs">{{ uiText('端口', 'Port') }}</span><input v-model.number="node.port" type="number" min="1" max="65535" class="input input-sm w-full font-mono" required :aria-invalid="invalid(i, 'port')"></label>
            <label><span class="label-text text-xs">{{ uiText('用户名', 'Username') }}</span><input v-model="node.username" :type="showPasswords ? 'text' : 'password'" class="input input-sm w-full" autocomplete="off" spellcheck="false" :aria-invalid="invalid(i, 'username')"></label>
            <label><span class="label-text text-xs">{{ uiText('密码', 'Password') }}</span><input v-model="node.password" :type="showPasswords ? 'text' : 'password'" class="input input-sm w-full min-w-0" autocomplete="new-password" :aria-invalid="invalid(i, 'password')"></label>
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-sm btn-outline" @click="draft.nodes.push(emptyNode())"><PlusIcon class="size-4" />{{ uiText('添加节点', 'Add node') }}</button>
          <button class="btn btn-sm btn-ghost" type="button" :aria-pressed="showPasswords" @click="showPasswords = !showPasswords"><EyeSlashIcon v-if="showPasswords" class="size-4" /><EyeIcon v-else class="size-4" />{{ showPasswords ? uiText('隐藏凭据', 'Hide credentials') : uiText('显示凭据', 'Show credentials') }}</button>
        </div>
      </fieldset>
    </form>
    <p v-if="error" role="alert" class="mt-3 text-error text-sm break-words">{{ error }} <span v-if="errorField">({{ errorField }})</span></p>
    <button v-if="unknown" class="btn btn-sm mt-3" type="button" :disabled="busy" @click="reconcile">{{ uiText('读取并核对结果', 'Read and reconcile result') }}</button>
    <template #footer><div class="flex justify-end gap-2"><button class="btn btn-sm" type="button" :disabled="busy" @click="close">{{ uiText('取消', 'Cancel') }}</button><button class="btn btn-primary btn-sm" type="submit" form="manual-subscription-form" :disabled="busy || unknown">{{ busy ? uiText('正在导入…', 'Importing…') : uiText('整批导入', 'Import all') }}</button></div></template>
  </DrawerCard>
</template>

<style scoped>
@media (max-width: 48rem), (pointer: coarse) {
  .input, .btn { min-height: 2.75rem; }
  .input { font-size: 1rem; }
}
</style>
