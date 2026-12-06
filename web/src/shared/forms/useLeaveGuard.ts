import { inject, onMounted, onScopeDispose, type Ref } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, routerKey } from 'vue-router'
import { useI18n } from 'vue-i18n'

/** Guard actual unsaved work, not query loading. Browser unload uses its native safe prompt. */
export function useLeaveGuard(dirty: Readonly<Ref<boolean>>) {
  const { t } = useI18n()
  const router = inject(routerKey, undefined)
  const confirm = () => !dirty.value || window.confirm(t('common.discardPrompt'))
  if (router) {
    onBeforeRouteLeave(confirm)
    onBeforeRouteUpdate(confirm)
  }
  const beforeUnload = (event: BeforeUnloadEvent) => {
    if (!dirty.value) return
    event.preventDefault()
    event.returnValue = ''
  }
  onMounted(() => window.addEventListener('beforeunload', beforeUnload))
  onScopeDispose(() => window.removeEventListener('beforeunload', beforeUnload))
  return { confirm }
}
