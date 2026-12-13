/** One logical read at a time per key, with latest-request ownership of writes.
 * No response cache: a settled request is always read again. Mutations must
 * invalidate or force a new read so a pre-write snapshot cannot be reused.
 */
export function createLatestRequest<T>() {
  let generation = 0
  let active: { key: string; promise: Promise<T> } | undefined

  function run(key: string, read: (isCurrent: () => boolean) => Promise<T>, force = false): Promise<T> {
    if (!force && active?.key === key) return active.promise
    const request = ++generation
    const isCurrent = () => request === generation
    let pending: Promise<T>
    try {
      pending = read(isCurrent)
    } catch (error) {
      pending = Promise.reject(error)
    }
    const promise = pending.finally(() => {
      if (isCurrent()) active = undefined
    })
    active = { key, promise }
    return promise
  }

  function invalidate() {
    generation++
    active = undefined
  }

  return { run, invalidate }
}
