const MAX_CACHE_ENTRIES = 500;
const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/;
const AVATAR_PROXY_PATHNAME_RE =
  /^\/api\/v1\/zalo\/accounts\/([^/]+)\/media\/proxy$/;

const resignedCache = new Map<string, string>();
const inFlight = new Map<string, Promise<string | null>>();
const attemptedUrls = new Set<string>();

function addBoundedSet(set: Set<string>, value: string): void {
  if (set.has(value)) return;
  if (set.size >= MAX_CACHE_ENTRIES) {
    const oldest = set.values().next().value;
    if (oldest !== undefined) {
      set.delete(oldest);
    }
  }
  set.add(value);
}

function setBoundedMap(map: Map<string, string>, key: string, value: string): void {
  if (map.has(key)) {
    map.delete(key);
  } else if (map.size >= MAX_CACHE_ENTRIES) {
    const oldest = map.keys().next().value;
    if (oldest !== undefined) {
      map.delete(oldest);
    }
  }
  map.set(key, value);
}

function extractProxyAccountId(src: string): string | null {
  if (!src || CONTROL_CHARS_RE.test(src)) return null;

  let parsed: URL;
  try {
    if (src.startsWith("/")) {
      if (src.startsWith("//") || src.startsWith("/\\")) return null;
      parsed = new URL(src, "https://vazy.invalid");
      if (parsed.origin !== "https://vazy.invalid") return null;
    } else if (/^https?:\/\//i.test(src)) {
      parsed = new URL(src);
      if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;
    } else {
      return null;
    }
  } catch {
    return null;
  }

  const match = AVATAR_PROXY_PATHNAME_RE.exec(parsed.pathname);
  if (!match?.[1]) return null;

  const token = parsed.searchParams.get("token");
  if (!token || !token.trim()) return null;

  try {
    const decoded = decodeURIComponent(match[1]).trim();
    if (!decoded || decoded.includes("/") || CONTROL_CHARS_RE.test(decoded)) {
      return null;
    }
    return decoded;
  } catch {
    return null;
  }
}

export async function resignAvatarProxyUrl(src: string): Promise<string | null> {
  const trimmed = src.trim();
  if (!trimmed) return null;

  const cached = resignedCache.get(trimmed);
  if (cached) return cached;

  const existing = inFlight.get(trimmed);
  if (existing) return existing;

  if (attemptedUrls.has(trimmed)) return null;

  const accountId = extractProxyAccountId(trimmed);
  if (!accountId) return null;

  addBoundedSet(attemptedUrls, trimmed);

  const requestPromise = (async (): Promise<string | null> => {
    try {
      const res = await fetch(
        `/api/v1/zalo/accounts/${encodeURIComponent(accountId)}/media/resign`,
        {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ urls: [trimmed] }),
        },
      );
      if (!res.ok) return null;

      const body = (await res.json()) as { urls?: Record<string, unknown> };
      const rawNext = body.urls?.[trimmed];
      if (typeof rawNext !== "string") return null;

      const nextUrl = rawNext.trim();
      if (!nextUrl || nextUrl === trimmed) return null;

      addBoundedSet(attemptedUrls, nextUrl);
      setBoundedMap(resignedCache, trimmed, nextUrl);
      return nextUrl;
    } catch {
      return null;
    } finally {
      inFlight.delete(trimmed);
    }
  })();

  inFlight.set(trimmed, requestPromise);
  return requestPromise;
}
