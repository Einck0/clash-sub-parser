import { ApiError } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'

/** A rejected command is retryable after correction; a lost receipt is not.
 * Transport intentionally exposes no raw body. A 2xx parse error still proves
 * acceptance, whereas transport loss / 5xx does not prove either outcome.
 */
export function mutationFailure(error: unknown): 'accepted' | 'unknown' | 'rejected' {
  if (error instanceof ApiError && error.status >= 200 && error.status < 300) return 'accepted'
  return classifyMutationFailure(error)
}
export function receiptID(value: unknown): string | undefined {
  if (!value || typeof value !== 'object' || !('id' in value) || typeof value.id !== 'string' || !value.id.trim()) return undefined
  return value.id
}
