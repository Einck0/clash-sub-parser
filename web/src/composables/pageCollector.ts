/** Publish paginated snapshots only after one stable total and unique identities.
 * A changing total, repeated page or lack of progress must never become a
 * successful partial selection. The caller retains its prior snapshot on error.
 */
export function createPageCollector<T>(identity: (item: T) => string, message: () => string) {
  const items: T[] = []
  const ids = new Set<string>()
  let expectedTotal: number | undefined

  function append(page: T[], total: unknown): boolean {
    if (!Array.isArray(page) || typeof total !== 'number' || !Number.isSafeInteger(total) || total < 0) {
      throw new Error(message())
    }
    if ((expectedTotal !== undefined && total !== expectedTotal) || items.length + page.length > total || (!page.length && items.length < total)) {
      throw new Error(message())
    }
    const pageIds = new Set<string>()
    for (const item of page) {
      const id = identity(item)
      if (typeof id !== 'string' || !id.trim() || ids.has(id) || pageIds.has(id)) throw new Error(message())
      pageIds.add(id)
    }
    expectedTotal = total
    for (const id of pageIds) ids.add(id)
    for (const item of page) items.push(item)
    return items.length === expectedTotal
  }

  return { items, append }
}
