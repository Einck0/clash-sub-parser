import type { Ref } from 'vue'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'

/** Configuration consumes the application-wide leave protection, not a second guard. */
export function useConfigurationGuard(dirty: Readonly<Ref<boolean>>, _message?: () => string) {
  return useLeaveGuard(dirty).confirm
}
