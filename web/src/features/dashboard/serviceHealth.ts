import { ref, type InjectionKey } from 'vue'
import { api } from '../../api/client'
import { displayText } from '../../utils/displayNames'
import type { HealthStatus } from './dashboardTypes'

// One observation per console. A dashboard reload also updates the navigation bar.
export const serviceHealthKey: InjectionKey<ReturnType<typeof createServiceHealth>> = Symbol('serviceHealth')

export function createServiceHealth() {
  const healthStatus = ref<HealthStatus>('checking')
  const healthLatency = ref<number | null>(null)
  const healthError = ref('')
  const refreshingHealth = ref(false)

  async function checkHealth() {
    if (refreshingHealth.value) return
    refreshingHealth.value = true
    const start = Date.now()
    try {
      await api.get('/healthz')
      healthLatency.value = Math.max(0, Date.now() - start)
      healthStatus.value = 'healthy'
      healthError.value = ''
    } catch (error) {
      healthLatency.value = null
      healthStatus.value = 'unhealthy'
      healthError.value = displayText(error instanceof Error ? error.message : String(error))
    } finally {
      refreshingHealth.value = false
    }
  }

  return { healthStatus, healthLatency, healthError, refreshingHealth, checkHealth }
}
