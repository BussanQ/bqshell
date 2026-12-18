import { api } from './bridge'
import type { Entry } from './types'

type Listing = { path: string; home: string; entries: Entry[] }
const localReads = new Map<string, Promise<Listing>>()

// Share only overlapping local reads. A later refresh must see changes on disk.
export function listDirectory(session: string, path: string) {
  const read = () => api<Listing>('file.list', { session, path })
  if (session !== 'local') return read()
  const pending = localReads.get(path)
  if (pending) return pending
  const result = read().finally(() => localReads.delete(path))
  localReads.set(path, result)
  return result
}

// A single large directory can otherwise fill a cache bounded only by path count.
export function cacheDirectory<T>(
  cache: Map<string, T>,
  path: string,
  value: T,
  count: (v: T) => number,
  limit: number,
) {
  cache.delete(path)
  cache.set(path, value)
  let size = 0
  for (const entry of cache.values()) size += count(entry)
  while (cache.size > limit || size > 10000) {
    const key = cache.keys().next().value!
    size -= count(cache.get(key)!)
    cache.delete(key)
  }
}
