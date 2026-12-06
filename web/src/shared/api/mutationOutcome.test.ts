import { describe, expect, it } from 'vitest'
import { ApiError, StaleSessionError, createApi } from './transport'
import { classifyMutationFailure } from './mutationOutcome'

describe('shared mutation failure classification', () => {
  it.each([400, 401, 403, 404, 409, 412, 422, 429])('recognizes an explicit HTTP %s rejection', status => {
    expect(classifyMutationFailure(new ApiError(status, 'rejected'))).toBe('rejected')
  })
  it.each([
    new ApiError(200, 'invalid_response'), new ApiError(201, 'invalid_response'), new ApiError(422, 'invalid_response'),
    new ApiError(0, 'network_error'), new ApiError(409, 'network_error'), new ApiError(408, 'timeout'), new ApiError(499, 'cancelled'), new ApiError(503, 'unavailable'),
    new DOMException('Interrupted', 'AbortError'), new StaleSessionError(), new Error('unknown'), { status: 409, code: 'rejected' }, undefined,
  ])('requires reconciliation for %s, never permission to replay', error => {
    expect(classifyMutationFailure(error)).toBe('unknown')
  })
  it.each([200, 201, 202])('classifies actual transport parsing failures as unknown even with HTTP %s success', async status => {
    const api = createApi({ fetcher: async () => new Response('{truncated', { status }), credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized() {} })
    const error = await api.post('/api/v1/publications', {}).catch(error => error)
    expect(error).toMatchObject({ status, code: 'invalid_response' })
    expect(classifyMutationFailure(error)).toBe('unknown')
  })
})
