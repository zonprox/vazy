import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { resignAvatarProxyUrl } from "../src/lib/avatar-resign.ts";

describe("resignAvatarProxyUrl", () => {
  it("ignores empty and non-proxy URLs without fetching", async () => {
    let calls = 0;
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async () => {
      calls += 1;
      return new Response("{}", { status: 200 });
    }) as typeof fetch;

    try {
      assert.equal(await resignAvatarProxyUrl(""), null);
      assert.equal(await resignAvatarProxyUrl("   "), null);
      assert.equal(await resignAvatarProxyUrl("https://cdn.example.com/avatar.jpg"), null);
      assert.equal(
        await resignAvatarProxyUrl("https://host.example/api/v1/zalo/accounts/acc-1/media/blob/1"),
        null,
      );
      assert.equal(
        await resignAvatarProxyUrl("//evil.example/api/v1/zalo/accounts/acc-1/media/proxy?token=1"),
        null,
      );
      assert.equal(
        await resignAvatarProxyUrl("/api/v1/zalo/accounts/acc-1/media/proxy"),
        null,
      );
      assert.equal(
        await resignAvatarProxyUrl("/api/v1/zalo/accounts/acc-1/media/proxy?token="),
        null,
      );
      assert.equal(
        await resignAvatarProxyUrl("/api/v1/zalo/accounts/acc-1/media/blob/blob-1"),
        null,
      );
      assert.equal(calls, 0);
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it("supports origin-prefixed http(s) media proxy URLs and still tracks single-shot semantics", async () => {
    const fullExpiredUrl =
      "https://vazy.example.com/api/v1/zalo/accounts/acc-origin/media/proxy?v=1&token=expired-full";
    const fullFreshUrl =
      "https://vazy.example.com/api/v1/zalo/accounts/acc-origin/media/proxy?token=fresh-full";
    const requests: Array<{ url: string; body: string | null }> = [];

    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      requests.push({
        url: typeof input === "string" ? input : input.toString(),
        body: typeof init?.body === "string" ? init.body : null,
      });
      return new Response(JSON.stringify({ urls: { [fullExpiredUrl]: fullFreshUrl } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    try {
      const next = await resignAvatarProxyUrl(fullExpiredUrl);
      assert.equal(next, fullFreshUrl);
      assert.equal(requests.length, 1);
      assert.equal(requests[0]?.url, "/api/v1/zalo/accounts/acc-origin/media/resign");
      assert.deepEqual(JSON.parse(requests[0]?.body ?? "{}"), { urls: [fullExpiredUrl] });

      // Resigned full URL must not trigger a second /media/resign call.
      assert.equal(await resignAvatarProxyUrl(fullFreshUrl), null);
      assert.equal(requests.length, 1);
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it("resigns proxy URLs once, deduplicates concurrent calls, caches results, and never re-resigns returned URLs", async () => {
    const expiredUrl = "/api/v1/zalo/accounts/acc-1/media/proxy?token=expired-1";
    const freshUrl = "/api/v1/zalo/accounts/acc-1/media/proxy?token=fresh-1";
    const requests: Array<{ url: string; method: string; body: string | null }> = [];
    let resolveFetch!: (value: Response) => void;
    const fetchGate = new Promise<Response>((resolve) => {
      resolveFetch = resolve;
    });

    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      requests.push({
        url: typeof input === "string" ? input : input.toString(),
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : null,
      });
      return fetchGate;
    }) as typeof fetch;

    try {
      // Launch two concurrent calls for the same expired proxy URL.
      const p1 = resignAvatarProxyUrl(expiredUrl);
      const p2 = resignAvatarProxyUrl(expiredUrl);

      assert.equal(requests.length, 1);
      assert.equal(requests[0]?.method, "POST");
      assert.equal(requests[0]?.url, "/api/v1/zalo/accounts/acc-1/media/resign");
      assert.deepEqual(JSON.parse(requests[0]?.body ?? "{}"), { urls: [expiredUrl] });

      resolveFetch(
        new Response(JSON.stringify({ urls: { [expiredUrl]: freshUrl } }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      );

      const [r1, r2] = await Promise.all([p1, p2]);
      assert.equal(r1, freshUrl);
      assert.equal(r2, freshUrl);
      assert.equal(requests.length, 1);

      // Cached hit for original expired URL uses zero extra fetches.
      const cached = await resignAvatarProxyUrl(expiredUrl);
      assert.equal(cached, freshUrl);
      assert.equal(requests.length, 1);

      // If the returned resigned URL itself fails to load, calling resignAvatarProxyUrl(freshUrl)
      // must trigger zero second /media/resign requests.
      const secondAttempt = await resignAvatarProxyUrl(freshUrl);
      assert.equal(secondAttempt, null);
      assert.equal(requests.length, 1);
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it("marks failed resign attempts so the same URL is never retried", async () => {
    const failingUrl = "/api/v1/zalo/accounts/acc-2/media/proxy?token=bad-token";
    const sameUrlResp = "/api/v1/zalo/accounts/acc-3/media/proxy?token=same-token";
    let calls = 0;

    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls += 1;
      const url = typeof input === "string" ? input : input.toString();
      if (url.includes("acc-2")) {
        return new Response("{}", { status: 403 });
      }
      return new Response(JSON.stringify({ urls: { [sameUrlResp]: sameUrlResp } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    try {
      assert.equal(await resignAvatarProxyUrl(failingUrl), null);
      assert.equal(await resignAvatarProxyUrl(failingUrl), null);
      assert.equal(calls, 1);

      assert.equal(await resignAvatarProxyUrl(sameUrlResp), null);
      assert.equal(await resignAvatarProxyUrl(sameUrlResp), null);
      assert.equal(calls, 2);
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it("bounds internal caches to 500 entries by evicting oldest entries", async () => {
    let calls = 0;
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
      calls += 1;
      const parsed = JSON.parse(typeof init?.body === "string" ? init.body : "{}") as {
        urls?: string[];
      };
      const raw = parsed.urls?.[0] ?? "";
      return new Response(JSON.stringify({ urls: { [raw]: `${raw}-next` } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    try {
      for (let i = 0; i < 505; i += 1) {
        const src = `/api/v1/zalo/accounts/acc-bound/media/proxy?token=tok-${i}`;
        const next = await resignAvatarProxyUrl(src);
        assert.equal(next, `${src}-next`);
      }
      assert.equal(calls, 505);

      // Recent entry (within 500 limit) should still be cached (0 new fetch calls).
      const recent = await resignAvatarProxyUrl(
        "/api/v1/zalo/accounts/acc-bound/media/proxy?token=tok-504",
      );
      assert.equal(recent, "/api/v1/zalo/accounts/acc-bound/media/proxy?token=tok-504-next");
      assert.equal(calls, 505);
    } finally {
      globalThis.fetch = origFetch;
    }
  });
});
