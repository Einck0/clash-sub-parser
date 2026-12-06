export type StorageArea = 'localStorage' | 'sessionStorage'

export function readStorage(area: StorageArea, key: string): string | null {
  try { return window[area].getItem(key) } catch { return null }
}

export function writeStorage(area: StorageArea, key: string, value: string | null): void {
  try {
    if (value === null) window[area].removeItem(key)
    else window[area].setItem(key, value)
  } catch { /* Restricted storage must not prevent an in-memory session. */ }
}
