import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import { pathToFileURL } from "node:url";

const WEB_ROOT = resolve(import.meta.dirname, "..");

registerHooks({
  resolve(specifier, ctx, next) {
    if (specifier.startsWith("@/")) {
      const target = `${resolve(WEB_ROOT, "src", specifier.slice(2))}.ts`;
      return { shortCircuit: true, url: pathToFileURL(target).href };
    }
    return next(specifier, ctx);
  },
});

const { api } = await import("../src/lib/api.ts");
const { zaloApi } = await import("../src/lib/api-zalo.ts");

describe("M4 API & ZaloAPI Contract Serialization", () => {
  it("serializes proxy test, recalled messages, task Zalo To-Do sync, and account update payloads accurately", async () => {
    const calls: Array<{ url: string; method: string; body: string | null }> = [];
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      calls.push({
        url,
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : null,
      });
      return new Response(
        JSON.stringify({
          ok: true,
          latency_ms: 42,
          messages: [],
          stickers: [],
          friends: [],
          extra: {},
          task: {
            id: "t-1",
            account_id: "acc-1",
            account_label: "Work",
            title: "Task",
            description: "",
            status: "new",
            progress_pct: 0,
            priority: "medium",
            requester_uid: "",
            assignee_uid: "",
            source_thread_id: "",
            visibility: "private",
            zalo_reminder_id: "",
            due_at: 0,
            updated_at: 1,
          },
          zalo_sync_fallback: true,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }) as typeof fetch;

    try {
      await api.accounts.testProxy({ proxy_url: "socks5://proxy.example.com:1080" });
      await api.accounts.update("acc-1", { auto_recover_kick: true });
      await api.inbox.listRecalled({ account_id: "acc-1", thread_id: "t-1", limit: 25 });
      await api.tasks.create({ account_id: "acc-1", title: "Follow up", sync_to_zalo: true });
      const synced = await api.tasks.syncZalo("t-1");
      assert.equal(synced.zalo_sync_fallback, true);

      await zaloApi.inbox.sendGif("acc-1", "t-1", {
        url: "https://media.giphy.com/media/abc/giphy.gif",
        width: 320,
        height: 240,
      });
      await zaloApi.inbox.getMessageStatus("acc-1", "t-1", "msg-99");
      await zaloApi.stickers.getPersonalized("acc-1");
      await zaloApi.stickers.updatePersonalized("acc-1", [11, 22, 33]);
      await zaloApi.stickers.suggest("acc-1", "hello");
      await zaloApi.contacts.getBlocked("acc-1");
      await zaloApi.contacts.getProfileExtra("acc-1", "u-7");
      await zaloApi.groups.leave("acc-1", "g-2", true);
      await zaloApi.groups.update("acc-1", "g-2", {
        settings: { lock_view_member: true },
      });
      await zaloApi.account.registerCatalog("acc-1");

      assert.deepEqual(
        calls.map((c) => `${c.method} ${c.url}`),
        [
          "POST /api/v1/zalo/proxy/test",
          "PATCH /api/v1/zalo/accounts/acc-1",
          "GET /api/v1/inbox/recalled?account_id=acc-1&thread_id=t-1&limit=25",
          "POST /api/v1/tasks",
          "POST /api/v1/tasks/t-1/sync-zalo",
          "POST /api/v1/zalo/accounts/acc-1/threads/t-1/send-gif",
          "GET /api/v1/zalo/accounts/acc-1/threads/t-1/messages/msg-99/status",
          "GET /api/v1/zalo/accounts/acc-1/stickers/personalized",
          "PUT /api/v1/zalo/accounts/acc-1/stickers/personalized",
          "GET /api/v1/zalo/accounts/acc-1/stickers/suggestion?keyword=hello",
          "GET /api/v1/zalo/accounts/acc-1/friends/blocked",
          "GET /api/v1/zalo/accounts/acc-1/friends/u-7/extra",
          "POST /api/v1/zalo/accounts/acc-1/groups/g-2/leave",
          "PATCH /api/v1/zalo/accounts/acc-1/groups/g-2",
          "POST /api/v1/zalo/accounts/acc-1/business/catalogs/register",
        ],
      );

      assert.deepEqual(JSON.parse(calls[0]!.body!), {
        proxy_url: "socks5://proxy.example.com:1080",
      });
      assert.deepEqual(JSON.parse(calls[1]!.body!), { auto_recover_kick: true });
      assert.deepEqual(JSON.parse(calls[8]!.body!), { sticker_ids: [11, 22, 33] });
      assert.deepEqual(JSON.parse(calls[12]!.body!), { silent: true });
      assert.deepEqual(JSON.parse(calls[13]!.body!), {
        settings: { lock_view_member: true },
      });
    } finally {
      globalThis.fetch = origFetch;
    }
  });
});
