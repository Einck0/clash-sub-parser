import { ApiError } from './transport'

export type MutationFailure = 'rejected' | 'unknown'

/**
 * Classify a failed write, not a canonical read. Only an explicit HTTP client
 * rejection permits another user submission. Timeouts, invalid 2xx bodies,
 * network/abort/stale-session errors and unrecognized failures may have committed.
 * This helper neither retries nor decides domain-specific reconciliation/IDs.
 * Once a write was accepted, a later read failure cannot undo that receipt.
 */
export function classifyMutationFailure(error: unknown): MutationFailure {
  return error instanceof ApiError
    && error.status >= 400 && error.status < 500
    && error.status !== 408 && error.status !== 499
    && error.code !== 'invalid_response' && error.code !== 'network_error'
    ? 'rejected' : 'unknown'
}
