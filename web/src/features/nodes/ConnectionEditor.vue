<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import { createConfirmation } from '../probes/confirmation'
import { connectionDraft, connectionPatch, nodeDetail, type Credentials, type InventoryNode } from './inventoryModel'
const props = defineProps<{ node: InventoryNode; confirmed: boolean }>()
const emit = defineEmits<{ dirty: [value: boolean]; saved: [node: InventoryNode]; cancel: [] }>()
const { t } = useI18n(); const { api, session, queryClient } = useServices()
let active = true
let initial = connectionDraft(props.node); const draft = reactive(connectionDraft(props.node)); const baseline = ref(JSON.stringify(initial))
const write = createConfirmation<true>(); const { state } = write
const dirty = computed(() => JSON.stringify(draft) !== baseline.value)
watch(dirty, value => emit('dirty', value), { immediate: true })
const writable = computed(() => props.confirmed && ['idle','rejected'].includes(state.value) && session.canRead.value)
const protocol = computed(() => props.node.protocol.toLowerCase())
const fields = computed(() => {
  const result: (keyof Credentials)[] = []
  if (['vmess','vless','tuic'].includes(protocol.value)) result.push('uuid')
  if (['ss','shadowsocks','trojan','hysteria2','tuic','http','socks5','anytls'].includes(protocol.value)) result.push('password')
  if (['ss','shadowsocks'].includes(protocol.value)) result.push('method')
  if (protocol.value === 'vmess') result.push('alter_id')
  if (['http','socks5'].includes(protocol.value)) result.push('username')
  if (protocol.value === 'wireguard') result.push('public_key','private_key','pre_shared_key','mtu')
  if (protocol.value === 'tuic') result.push('congestion_control','udp_relay_mode')
  return result
})
function secret(key: keyof Credentials) { return ['password','private_key','pre_shared_key'].includes(key) }
function update(key: keyof Credentials, event: Event) {
  const value = (event.target as HTMLInputElement).value
  Object.assign(draft.credentials, { [key]: ['alter_id','mtu'].includes(key) ? Number(value) : value })
}
function list(key: 'local_address' | 'dns' | 'alpn') { return (draft.credentials[key] ?? []).join('\n') }
function updateList(key: 'local_address' | 'dns' | 'alpn', event: Event) { draft.credentials[key] = (event.target as HTMLTextAreaElement).value.split('\n').map(v => v.trim()).filter(Boolean) }
const reserved = ref((draft.credentials.reserved ?? []).join(','))
const reservedValid = computed(() => { const value = draft.credentials.reserved; return value === undefined || (Array.isArray(value) && (value.length === 0 || value.length === 3) && value.every(byte => Number.isInteger(byte) && byte >= 0 && byte <= 255)) })
function updateReserved(event: Event) { reserved.value = (event.target as HTMLInputElement).value; draft.credentials.reserved = reserved.value.trim() ? reserved.value.split(',').map(value => /^\d{1,3}$/.test(value.trim()) ? Number(value.trim()) : NaN) : [] }
const transportKey = ref('')
function addTransport() { const key = transportKey.value.trim(); if (!key) return; draft.credentials.transport ??= {}; if (!(key in draft.credentials.transport)) draft.credentials.transport[key] = ''; transportKey.value = '' }
async function confirm() { const node = nodeDetail(await api.get(`/api/v1/nodes/${encodeURIComponent(props.node.logical_id)}`), props.node.logical_id); if (!active) throw new Error('disposed'); baseline.value = JSON.stringify(draft); emit('dirty', false); emit('saved', node) }
async function save() {
  if (!writable.value || !reservedValid.value) return
  await write.submit(async () => { await queryClient.cancelQueries({ queryKey: ['nodes','detail',props.node.logical_id] }); if (!active) throw new Error('disposed'); await api.patch(`/api/v1/nodes/${encodeURIComponent(props.node.logical_id)}/connection`, connectionPatch(initial, draft)); return true }, confirm)
}
async function reload() {
  if (state.value === 'accepted') { await write.reconcile(confirm); return }
  if (!window.confirm(t('nodeDesk.discard'))) return
  try { const node = nodeDetail(await api.get(`/api/v1/nodes/${encodeURIComponent(props.node.logical_id)}`), props.node.logical_id); if (!active) return; initial = connectionDraft(node); Object.assign(draft, connectionDraft(node)); baseline.value = JSON.stringify(draft); write.reset(); emit('saved', node) } catch { /* Keep unconfirmed state and entered values. */ }
}
function cancel() { if (!dirty.value || window.confirm(t('nodeDesk.discard'))) { emit('dirty', false); emit('cancel') } }
const unregister = session.registerCleanup(() => { active = false; write.reset(); draft.credentials = {}; draft.server = ''; draft.display_name = '' })
onScopeDispose(() => { active = false; unregister(); write.reset(); draft.credentials = {} })
</script>
<template>
  <form class="connection-editor" @submit.prevent="save"><p class="muted">{{ t('nodeDesk.credentialsHint') }}</p>
    <p v-if="!confirmed" role="alert">{{ t('nodeDesk.readFailed') }}</p>
    <fieldset :disabled="!writable"><div class="connection-grid">
      <label>{{ t('nodeDesk.name') }}<input v-model="draft.display_name" required /></label><label>{{ t('nodeDesk.server') }}<input v-model="draft.server" required /></label><label>{{ t('nodeDesk.port') }}<input v-model.number="draft.port" type="number" required min="1" max="65535" /></label>
      <label v-for="key in fields" :key="key">{{ t(`nodeDesk.${key}`) }}<input :value="String(draft.credentials[key] ?? (key === 'pre_shared_key' ? draft.credentials.preshared_key : '') ?? '')" :type="secret(key) ? 'password' : ['alter_id','mtu'].includes(key) ? 'number' : 'text'" autocomplete="off" spellcheck="false" @input="update(key, $event)" /></label>
      <template v-if="protocol === 'wireguard'"><label v-for="key in (['local_address','dns'] as const)" :key="key">{{ t(`nodeDesk.${key}`) }}<textarea :value="list(key)" rows="3" @input="updateList(key, $event)" /></label><label>{{ t('nodeDesk.reserved') }}<input :value="reserved" :aria-invalid="!reservedValid" pattern="(?:[0-9]{1,3},[0-9]{1,3},[0-9]{1,3})?" @input="updateReserved" /><small v-if="!reservedValid" role="alert">{{ t('nodeDesk.invalidReserved') }}</small></label></template>
      <template v-else><label>{{ t('nodeDesk.sni') }}<input v-model="draft.credentials.sni" /></label><label>{{ t('nodeDesk.alpn') }}<textarea :value="list('alpn')" rows="2" @input="updateList('alpn', $event)" /></label><label class="check"><input v-model="draft.credentials.disable_sni" type="checkbox" />{{ t('nodeDesk.disable_sni') }}</label></template>
    </div><details><summary>{{ t('nodeDesk.transport') }}</summary><div v-for="(_, key) in draft.credentials.transport" :key="key" class="transport-row"><label>{{ key }}<input v-model="draft.credentials.transport![key]" autocomplete="off" /></label><UiButton @click="delete draft.credentials.transport![key]">{{ t('nodeDesk.remove') }}</UiButton></div><div class="transport-row"><label>{{ t('nodeDesk.transportKey') }}<input v-model="transportKey" /></label><UiButton @click="addTransport">{{ t('nodeDesk.addTransport') }}</UiButton></div></details></fieldset>
    <footer><p v-if="state !== 'idle'" role="status">{{ t(`nodeDesk.${state}`) }}</p><UiButton v-if="['accepted','uncertain','conflict'].includes(state)" @click="reload">{{ t('nodeDesk.reload') }}</UiButton><UiButton @click="cancel">{{ t('nodeDesk.cancel') }}</UiButton><UiButton type="submit" variant="primary" :disabled="!writable || !dirty || !reservedValid" :busy="state === 'submitting'">{{ t('nodeDesk.save') }}</UiButton></footer>
  </form>
</template>
<style scoped>
.connection-editor { display: grid; gap: 16px; }
fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
.connection-grid { display: grid; grid-template-columns: repeat(2,minmax(0,1fr)); gap: 16px; }
label { display: grid; gap: 6px; min-width: 0; }
.check { display: flex; align-items: center; gap: 8px; }
.check input { width: 20px; }
textarea { width: 100%; font: inherit; color: var(--ink); background: var(--surface); border: 1px solid var(--control-line); padding: 10px; border-radius: var(--radius-control); resize: vertical; }
.transport-row, footer { display: flex; flex-wrap: wrap; align-items: end; gap: 10px; margin-top: 12px; }
.transport-row label { flex: 1; }
summary { cursor: pointer; margin-top: 20px; }
footer { border-top: 1px solid var(--line); padding-top: 16px; }
footer p { flex: 1 1 100%; }
@media(max-width:600px) { .connection-grid { grid-template-columns: 1fr; } }
</style>
