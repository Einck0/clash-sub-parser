// Fixed public DTOs for DNS consumer tests only, never runtime-readiness evidence.
import type { ProbeDNSStatus } from './dnsTypes'

export const probeFixture = (overrides: Partial<ProbeDNSStatus> = {}): ProbeDNSStatus => ({
  state: 'not_started',
  source: 'saved',
  settings_revision: 3,
  generation: null,
  node_source: 'nameserver',
  bootstrap_source: 'auto',
  diagnostics: [],
  active_fields: ['nameserver'],
  export_only_fields: ['listen'],
  target_resolution: 'remote_except_l3',
  ...overrides,
})
