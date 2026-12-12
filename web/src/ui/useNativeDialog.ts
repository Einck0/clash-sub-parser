import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useBodyScrollLock } from '../composables/useBodyScrollLock'

// Parent guards may reject a close. Restore the opener only after the model changes.
export function useNativeDialog(visible: () => boolean, requestClose: () => void) {
  const dialog = ref<HTMLDialogElement>()
  let opener: HTMLElement | null = null
  useBodyScrollLock(visible)

  function restore() {
    const target = opener
    opener = null
    if (!target?.isConnected || target.closest('[hidden], [inert], dialog:not([open])')) return
    if (document.querySelector('dialog[open]') && !target.closest('dialog[open]')) return
    target.focus({ preventScroll: true })
  }

  async function sync(open: boolean) {
    await nextTick()
    const node = dialog.value
    if (!node || open !== visible()) return
    if (!open) {
      if (node.open) node.close()
      restore()
    } else if (!node.open) {
      if (!opener && document.activeElement instanceof HTMLElement) opener = document.activeElement
      node.showModal()
    }
  }

  function onNativeClose() {
    if (!dialog.value || dialog.value.open || !visible()) return
    requestClose()
    // A native close (e.g. method=dialog) already hid the dialog. Reconcile a veto.
    void sync(true)
  }

  watch(visible, sync)
  onMounted(() => sync(visible()))
  onUnmounted(restore)
  return { dialog, onNativeClose }
}
