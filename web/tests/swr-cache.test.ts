import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  clearAllCache,
  fetchCached,
  getCached,
  invalidateCache,
  setCached,
} from "../src/lib/swr-cache.ts";
import { isSafeAccountStickerURL } from "../src/lib/recent-stickers.ts";

describe("recent-stickers URL validation", () => {
  it("allows only same-origin account-scoped media proxy URLs", () => {
    assert.equal(
      isSafeAccountStickerURL("acct-1", "/api/v1/zalo/accounts/acct-1/media/proxy?token=abc"),
      true,
    );
    assert.equal(
      isSafeAccountStickerURL("acct-1", "/api/v1/zalo/accounts/acct-2/media/proxy?token=abc"),
      false,
    );
    assert.equal(isSafeAccountStickerURL("acct-1", "https://evil.example/pixel.png"), false);
    assert.equal(isSafeAccountStickerURL("acct-1", "javascript:alert(1)"), false);
  });
});

describe("swr-cache", () => {
  it("stores, reads freshness, invalidates by prefix, and clears cleanly", () => {
    clearAllCache();
    setCached("scopes:acc-1", ["a"], 1_000, 100);
    setCached("contacts:acc-1:friends", ["b"], 1_000, 100);

    const freshHit = getCached<string[]>("scopes:acc-1", 500);
    assert.deepEqual(freshHit, { data: ["a"], fresh: true });

    const staleHit = getCached<string[]>("scopes:acc-1", 1_500);
    assert.deepEqual(staleHit, { data: ["a"], fresh: false });

    invalidateCache("scopes:");
    assert.equal(getCached("scopes:acc-1", 500), null);
    assert.deepEqual(getCached<string[]>("contacts:acc-1:friends", 500), {
      data: ["b"],
      fresh: true,
    });

    clearAllCache();
    assert.equal(getCached("contacts:acc-1:friends", 500), null);
  });

  it("deduplicates concurrent in-flight requests and caches resolved values", async () => {
    clearAllCache();
    let calls = 0;
    const fetcher = async () => {
      calls += 1;
      await new Promise((resolve) => setTimeout(resolve, 15));
      return { value: calls };
    };

    const [r1, r2] = await Promise.all([
      fetchCached("groups:acc-1:list", fetcher, { ttlMs: 10_000 }),
      fetchCached("groups:acc-1:list", fetcher, { ttlMs: 10_000 }),
    ]);

    assert.equal(calls, 1);
    assert.deepEqual(r1, { value: 1 });
    assert.deepEqual(r2, { value: 1 });

    // Cached fresh value returns without re-invoking fetcher.
    const r3 = await fetchCached("groups:acc-1:list", fetcher, { ttlMs: 10_000 });
    assert.equal(calls, 1);
    assert.deepEqual(r3, { value: 1 });

    // Force bypasses fresh cache.
    const r4 = await fetchCached("groups:acc-1:list", fetcher, { ttlMs: 10_000, force: true });
    assert.equal(calls, 2);
    assert.deepEqual(r4, { value: 2 });
  });
});
