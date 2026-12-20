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
type SafeError = { zh: string; en: string; field: string }
const errorState = ref<SafeError | null>(null)
const error = computed(() => errorState.value ? uiText(errorState.value.zh, errorState.value.en) : '')
const errorField = computed(() => errorState.value?.field ?? '')
const safeError = (zh: string, en: string, field = ''): SafeError => ({ zh, en, field })
function interpretError(cause: ApiError): SafeError {
  if (cause.status === 401) return safeError('登录已失效，请重新登录后重试。', 'Your session has expired. Sign in again, then retry.')
  if (cause.status === 403) return safeError('没有导入权限或安全校验未通过，请确认管理员身份并重新登录后重试。', 'Import permission or security verification failed. Check your administrator access and sign in again before retrying.')
  if (cause.status === 409) return safeError('导入请求冲突。请先读取订阅列表核对已有结果，再决定是否重试。', 'The import request conflicts with an earlier request. Read the subscription list to check the existing result before deciding whether to retry.')
  const fallback = safeError('无法导入。请检查订阅名称和各节点输入后重试。', 'Import could not be completed. Check the subscription name and each node, then retry.')
  if (cause.status !== 422 || cause.code !== 'invalid_manual_subscription') return fallback
  const details = cause.details as { field?: unknown } | undefined
  const field = details?.field
  if (typeof field !== 'string') return fallback
  const rowField = /^nodes\.([1-9]\d*)\.(name|server|port|username|password|object)$/.exec(field)
  const row = rowField ? Number(rowField[1]) : 0
  if (rowField && (!Number.isSafeInteger(row) || row > (submitted?.nodes.length ?? 0) || row > draft.value.nodes.length)) return fallback
  if (!rowField && !['name', 'nodes', 'enabled', 'object', 'body', 'idempotency_key'].includes(field)) return fallback
  const part = rowField?.[2] ?? field
  const reason = cause.message // Exact fixed producer messages only; never render this value.
  const rowError = (zh: string, en: string) => safeError(`节点 ${row} 的${zh}`, `Node ${row}: ${en}`, field)
  if (rowField) {
    if (part === 'port' && ['Port must be an integer between 1 and 65535', 'Invalid field type', 'Field cannot be null'].includes(reason)) return safeError(`节点 ${row} 的端口必须是 1 到 65535 之间的整数。`, `Node ${row}'s port must be an integer between 1 and 65535.`, field)
    if (part === 'name' && reason === 'A node name without control characters is required') return rowError('名称不能为空，且不能包含控制字符。', 'Enter a node name without control characters.')
    if (part === 'server' && reason === 'A single host or IP address without URL or authentication is required') return rowError('主机必须是单一主机名或 IP 地址，不能包含 URL、认证信息或空白。', 'Enter a single hostname or IP address without a URL, authentication information, or whitespace.')
    if (part === 'server' && reason === 'Duplicate HTTP connection in this batch') return rowError('HTTP 连接与本批其他节点重复，请删除重复项或修正连接配置。', 'This HTTP connection duplicates another node in this batch. Remove the duplicate or correct its connection settings.')
    if (part === 'server' && reason === 'HTTP node could not be normalized') return rowError('HTTP 连接无法规范化，请检查主机、端口和认证配置。', 'The HTTP connection could not be normalized. Check the host, port, and authentication settings.')
    if (part === 'username' && reason === 'Username and password must be provided together') return rowError('用户名和密码必须同时填写或同时留空。', 'Provide both username and password, or leave both empty.')
    if (part === 'username' && reason === 'Username must not contain control characters or surrounding whitespace') return rowError('用户名不能包含控制字符或首尾空白。', 'The username must not contain control characters or surrounding whitespace.')
    if (part === 'password' && reason === 'Password must not contain control characters or surrounding whitespace') return rowError('密码不能包含控制字符或首尾空白。', 'The password must not contain control characters or surrounding whitespace.')
  } else {
    if (part === 'name' && reason === 'A subscription name without control characters is required') return safeError('订阅名称不能为空，且不能包含控制字符。', 'Enter a subscription name without control characters.', field)
    if (part === 'nodes' && reason === 'At least one HTTP node is required') return safeError('请至少添加一个 HTTP 节点。', 'Add at least one HTTP node.')
    if (part === 'idempotency_key' && reason === 'A valid Idempotency-Key is required') return safeError('导入请求标识无效，请关闭面板后重新填写并提交。', 'The import request identifier is invalid. Close the panel, enter the draft again, and submit.')
    if (part === 'body' && reason === 'Request body exceeds the limit or cannot be read') return safeError('导入内容超过大小限制或无法读取，请减少节点数量后重试。', 'The import input exceeds the size limit or could not be read. Reduce the number of nodes and retry.')
  }
  if (part === 'object' && ['Expected a JSON object', 'Invalid JSON object', 'Expected one JSON object', 'Unknown or duplicate field'].includes(reason)) return rowField
    ? rowError('输入结构无效或包含未知、重复字段，请重新填写。', 'The input structure is invalid or contains unknown or duplicate fields. Enter the node again.')
    : safeError('导入输入结构无效或包含未知、重复字段，请关闭面板后重新填写。', 'The import input structure is invalid or contains unknown or duplicate fields. Close the panel and enter the draft again.')
  if (['Invalid field type', 'Field cannot be null'].includes(reason) && ['name', 'server', 'username', 'password'].includes(part)) {
    const labels = { name: ['名称', 'name'], server: ['主机', 'host'], username: ['用户名', 'username'], password: ['密码', 'password'] } as const
    const label = labels[part as keyof typeof labels]
    return rowField ? rowError(`${label[0]}必须是文本，不能为 null。`, `The ${label[1]} must be text and cannot be null.`)
      : safeError('订阅名称必须是文本，不能为 null。', 'The subscription name must be text and cannot be null.', field)
  }
  if (!rowField && ['Invalid field type', 'Field cannot be null'].includes(reason) && ['nodes', 'enabled'].includes(part)) return safeError('节点列表或启用选项格式无效，请关闭面板后重新填写。', 'The node list or enabled option has an invalid format. Close the panel and enter the draft again.')
  return fallback
}
const unconfirmedError = () => safeError('结果尚未确认。先读取订阅列表，再使用同一请求键核对；不会重复导入。', 'Result unconfirmed. Read the subscription list first, then reconcile with the same request key; import will not be repeated.')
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
  errorState.value = null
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
// Any draft edit (including row deletion/reordering) invalidates positional errors.
watch(draft, () => { if (!busy.value && !unknown.value) errorState.value = null }, { deep: true })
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
  errorState.value = null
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
      errorState.value = interpretError(cause)
      submitted?.nodes.forEach(n => { n.username = ''; n.password = '' })
      submitted = undefined
      key = ''
    } else {
      unknown.value = true
      errorState.value = unconfirmedError()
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
    if (epoch === session) errorState.value = safeError('读取列表失败，结果仍未确认，请重试核对。', 'Could not read the list; result remains unconfirmed. Retry reconciliation.')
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
    <p v-if="error" role="alert" class="mt-3 text-error text-sm break-words">{{ error }}</p>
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
