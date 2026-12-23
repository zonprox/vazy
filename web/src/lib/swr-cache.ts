interface CacheEntry<T> {
  data: T;
  expiresAt: number;
}

const DEFAULT_TTL_MS = 60_000;
const MAX_CACHE_ENTRIES = 250;

const store = new Map<string, CacheEntry<unknown>>();
const inFlight = new Map<string, Promise<unknown>>();

function touchEntry(key: string, entry: CacheEntry<unknown>) {
  store.delete(key);
  store.set(key, entry);
}

function evictOverflow() {
  while (store.size > MAX_CACHE_ENTRIES) {
    const oldest = store.keys().next().value;
    if (oldest === undefined) break;
    store.delete(oldest);
  }
}

export function getCached<T>(key: string, now = Date.now()): { data: T; fresh: boolean } | null {
  const entry = store.get(key);
  if (!entry) return null;
  touchEntry(key, entry);
  return {
    data: entry.data as T,
    fresh: now < entry.expiresAt,
  };
}

export function setCached<T>(key: string, data: T, ttlMs = DEFAULT_TTL_MS, now = Date.now()): void {
  const safeTtl = Math.max(0, ttlMs);
  touchEntry(key, {
    data,
    expiresAt: now + safeTtl,
  });
  evictOverflow();
}

export function invalidateCache(prefix: string): void {
  for (const key of Array.from(store.keys())) {
    if (key.startsWith(prefix)) {
      store.delete(key);
    }
  }
}

export function clearAllCache(): void {
  store.clear();
  inFlight.clear();
}

export async function fetchCached<T>(
  key: string,
  fetcher: () => Promise<T>,
  options?: { ttlMs?: number; force?: boolean },
): Promise<T> {
  const ttlMs = options?.ttlMs ?? DEFAULT_TTL_MS;
  if (!options?.force) {
    const hit = getCached<T>(key);
    if (hit?.fresh) {
      return hit.data;
    }
  }

  const pending = inFlight.get(key) as Promise<T> | undefined;
  if (pending) {
    return pending;
  }

  const req = fetcher()
    .then((data) => {
      setCached(key, data, ttlMs);
      return data;
    })
    .finally(() => {
      if (inFlight.get(key) === req) {
        inFlight.delete(key);
      }
    });

  inFlight.set(key, req);
  return req;
}
