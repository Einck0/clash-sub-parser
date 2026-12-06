import { inject, type ComputedRef, type InjectionKey, type Ref } from 'vue'
import type { QueryClient } from '@tanstack/vue-query'
import type { Api } from './api/transport'

export interface AuthStatus { mode: 'open' | 'protected'; authenticated: boolean; subject: string }
export type SessionState = 'checking' | 'ready' | 'signedOut' | 'error'
export type SessionFailure = 'unavailable' | 'invalid' | 'empty' | 'logoutUnconfirmed' | 'securityUnconfirmed' | null
export interface SecurityChange { admin_auth_enabled: boolean; export_auth_enabled: boolean; token?: string; clear_token?: boolean }
export interface SecuritySettings { token_configured: boolean; admin_auth_enabled: boolean; export_auth_enabled: boolean; admin_mode: 'open' | 'protected'; export_mode: 'open' | 'protected' }
export interface SecurityResult { outcome: 'confirmed' | 'unconfirmed' | 'rejected'; settings?: SecuritySettings }
export interface Session {
  knownToken: Readonly<Ref<string | null>>
  updateSecurity(change: SecurityChange): Promise<SecurityResult>
  state: Readonly<Ref<SessionState>>
  status: Readonly<Ref<Readonly<AuthStatus> | null>>
  failure: Readonly<Ref<SessionFailure>>
  pending: Readonly<Ref<boolean>>
  epoch: Readonly<Ref<number>>
  canRead: ComputedRef<boolean>
  probe(): Promise<void>
  login(token: string): Promise<boolean>
  logout(): Promise<void>
  registerCleanup(cleanup: () => void): () => void
  dispose(): void
}
export interface Services { api: Api; session: Session; queryClient: QueryClient }
export const servicesKey: InjectionKey<Services> = Symbol('csp.services')
export function useServices(): Services {
  const services = inject(servicesKey)
  if (!services) throw new Error('CSP services provider is missing')
  return services
}
