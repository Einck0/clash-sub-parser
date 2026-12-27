import { onScopeDispose } from 'vue'
import { t } from './locale'

const checks = new Set<() => boolean>()
function dirty() { return [...checks].some(check => check()) }
function onUnload(event: BeforeUnloadEvent) {
  if (!dirty()) return
  event.preventDefault()
  event.returnValue = true
}
export function useDraft(check: () => boolean) {
  if (!checks.size) window.addEventListener('beforeunload', onUnload)
  checks.add(check)
  onScopeDispose(() => {
    checks.delete(check)
    if (!checks.size) window.removeEventListener('beforeunload', onUnload)
  })
}
export function confirmDiscard() {
  return window.confirm(t('尚有未保存的更改。放弃更改并继续？', 'Discard unsaved changes and continue?'))
}
export function canLeave() { return !dirty() || confirmDiscard() }
