import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

const STRICT_CSP = [
  "default-src 'self'",
  "script-src 'self' https://challenges.cloudflare.com",
  "script-src-elem 'self' https://challenges.cloudflare.com",
  "style-src 'self'",
  "style-src-elem 'self'",
  "img-src 'self' data: blob:",
  "media-src 'self' blob:",
  "font-src 'self'",
  "connect-src 'self' ws://127.0.0.1:4173 https://challenges.cloudflare.com",
  "frame-src https://challenges.cloudflare.com",
  "object-src 'none'",
  "base-uri 'none'",
  "frame-ancestors 'none'",
  "require-trusted-types-for 'script'",
  "trusted-types vazy-turnstile",
].join("; ");

test.describe("Vazy Web UI (Mocked API + Strict Trusted Types CSP)", () => {
  test("first-run setup with Turnstile under active Trusted Types, bilingual EN/VI, and workspace navigation", async ({
    page,
  }) => {
    test.setTimeout(150_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    let initialized = false;
    let authenticated = false;
    const scopesState = new Map<string, Record<string, unknown>>([
      [
        "acc-1:t-1",
        {
          account_id: "acc-1",
          thread_id: "t-1",
          thread_type: "user",
          display_name: "Lan Client",
          avatar_url: "",
          labels: [],
          mode: "copilot",
          relation_role: "client",
          pronouns_profile: "chi_em",
          allow_auto_task: true,
          task_creation_mode: "auto",
          allow_status_query: true,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        },
      ],
      [
        "acc-1:g-2",
        {
          account_id: "acc-1",
          thread_id: "g-2",
          thread_type: "group",
          display_name: "Product Squad",
          avatar_url: "",
          labels: [],
          mode: "ignore",
          relation_role: "colleague",
          pronouns_profile: "minh_ban",
          allow_auto_task: false,
          task_creation_mode: "auto",
          allow_status_query: false,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        },
      ],
    ]);

    const accountsState = [
      {
        id: "acc-1",
        zalo_uid: "1001",
        label: "Work Zalo",
        color_tag: "blue",
        display_name: "Minh Nguyen",
        avatar_url: "",
        has_proxy: false,
        has_session: true,
        status: "connected",
        last_error: "",
        enabled: true,
        last_connected_at: Math.floor(Date.now() / 1000) - 60,
      },
    ];

    const providersState: Array<{
      id: string;
      provider_type: string;
      display_name: string;
      base_url: string;
      triage_model: string;
      reasoner_model: string;
      embedding_model: string;
      has_api_key: boolean;
      is_default: boolean;
      is_builtin: boolean;
      enabled: boolean;
    }> = [
      {
        id: "gemini",
        provider_type: "gemini",
        display_name: "Google Gemini",
        base_url: "",
        triage_model: "gemini-decision-2",
        reasoner_model: "gemini-helium",
        embedding_model: "gemini-embedding-2",
        has_api_key: true,
        is_default: true,
        is_builtin: true,
        enabled: true,
      },
      {
        id: "openai",
        provider_type: "openai",
        display_name: "OpenAI",
        base_url: "",
        triage_model: "gpt-5.4-mini",
        reasoner_model: "gpt-5.5",
        embedding_model: "text-embedding-3-small",
        has_api_key: false,
        is_default: false,
        is_builtin: true,
        enabled: false,
      },
    ];

    // Enforce strict Trusted Types CSP & Permissions-Policy on HTML shell exactly as Go server does
    await page.route("http://127.0.0.1:4173/", async (route) => {
      const response = await route.fetch();
      const headers = {
        ...response.headers(),
        "content-security-policy": STRICT_CSP,
        "permissions-policy": "camera=(), geolocation=(), microphone=()",
      };
      await route.fulfill({ response, headers });
    });

    // Stub Turnstile external script safely
    await page.route("https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/javascript",
        body: `
          window.turnstile = {
            render: function(_el, opts) {
              setTimeout(function() { opts.callback && opts.callback("mock-turnstile-token"); }, 20);
              return "mock-widget-1";
            },
            reset: function() {},
            remove: function() {}
          };
        `,
      });
    });

    // Mock realtime WebSocket endpoint so Vite preview emits zero WS console errors
    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    // Mock API endpoints per SPEC.md §4 & §9.1
    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: 'event: ready\ndata: {"epoch":"e-app-1","latest_seq":0}\n\n',
        });
        return;
      }

      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized,
            authenticated,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "1x00000000000000000000AA",
            ...(authenticated
              ? { admin: { username: "admin", display_name: "Owner", preferred_locale: "en" } }
              : {}),
          }),
        });
        return;
      }

      if (path === "/api/v1/setup/admin" && req.method() === "POST") {
        const body = req.postDataJSON() as { turnstile_token?: string };
        expect(body.turnstile_token).toBe("mock-turnstile-token");
        initialized = true;
        authenticated = true;
        await route.fulfill({
          status: 201,
          contentType: "application/json",
          body: JSON.stringify({
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
            csrf_ok: true,
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ accounts: accountsState }),
        });
        return;
      }

      if (path.startsWith("/api/v1/zalo/accounts/") && path.endsWith("/logout") && req.method() === "POST") {
        const id = path.split("/")[5];
        const acc = accountsState.find((a) => a.id === id);
        if (acc) {
          acc.has_session = false;
          acc.enabled = false;
          acc.status = "disconnected";
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }

      if (path.startsWith("/api/v1/zalo/accounts/") && req.method() === "PATCH") {
        const id = path.split("/")[5];
        const body = req.postDataJSON() as { label?: string; color_tag?: string; proxy_url?: string; enabled?: boolean };
        const acc = accountsState.find((a) => a.id === id);
        if (acc) {
          if (body.label) acc.label = body.label;
          if (body.color_tag) acc.color_tag = body.color_tag;
          if (body.proxy_url !== undefined) acc.has_proxy = body.proxy_url.length > 0;
          if (body.enabled !== undefined) acc.enabled = body.enabled;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ account: acc }),
        });
        return;
      }

      if (path.startsWith("/api/v1/zalo/accounts/") && req.method() === "DELETE") {
        const id = path.split("/")[5];
        const idx = accountsState.findIndex((a) => a.id === id);
        if (idx >= 0) accountsState.splice(idx, 1);
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (path === "/api/v1/approvals") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            approvals: [
              {
                id: "app-1",
                short_code: "A7K2",
                account_id: "acc-1",
                account_label: "Work Zalo",
                thread_id: "t-1",
                thread_name: "Lan Client",
                action_type: "send_reply",
                payload: { text: "Dạ em đã nhận thông tin và sẽ phản hồi trước 16:00 ạ." },
                confidence: 0.92,
                source_quote: "Khi nào xong báo chị nhé em",
                status: "pending",
                expires_at: Math.floor(Date.now() / 1000) + 1800,
                created_at: Math.floor(Date.now() / 1000),
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/scopes" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            scopes: Array.from(scopesState.values()),
          }),
        });
        return;
      }

      if (path.startsWith("/api/v1/scopes/") && req.method() === "GET") {
        const parts = path.split("/");
        const accountId = parts[4] ?? "acc-1";
        const threadId = parts[5] ?? "t-1";
        const key = `${accountId}:${threadId}`;
        const existing = scopesState.get(key) ?? {
          account_id: accountId,
          thread_id: threadId,
          thread_type: threadId.startsWith("g-") ? "group" : "user",
          display_name: threadId === "g-2" ? "Product Squad" : "Lan Client",
          avatar_url: "",
          labels: [],
          mode: "copilot",
          relation_role: "client",
          pronouns_profile: "chi_em",
          allow_auto_task: true,
          task_creation_mode: "auto",
          allow_status_query: true,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        };
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            found: scopesState.has(key),
            scope: existing,
          }),
        });
        return;
      }

      if (path.startsWith("/api/v1/scopes/") && path.endsWith("/takeover") && req.method() === "POST") {
        const parts = path.split("/");
        const accountId = parts[4] ?? "acc-1";
        const threadId = parts[5] ?? "t-1";
        const key = `${accountId}:${threadId}`;
        const body = req.postDataJSON() as { duration_minutes?: number };
        const durationMinutes = Number(body.duration_minutes ?? 0);
        const takeoverUntil =
          durationMinutes > 0 ? Math.floor(Date.now() / 1000) + durationMinutes * 60 : 0;
        const prev = scopesState.get(key) ?? {
          account_id: accountId,
          thread_id: threadId,
          thread_type: threadId.startsWith("g-") ? "group" : "user",
          display_name: threadId === "g-2" ? "Product Squad" : "Lan Client",
          avatar_url: "",
          labels: [],
          mode: "copilot",
          relation_role: "client",
          pronouns_profile: "chi_em",
          allow_auto_task: true,
          task_creation_mode: "auto",
          allow_status_query: true,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        };
        scopesState.set(key, {
          ...prev,
          account_id: accountId,
          thread_id: threadId,
          takeover_until: takeoverUntil,
        });
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ takeover_until: takeoverUntil }),
        });
        return;
      }

      if (path.startsWith("/api/v1/scopes/") && req.method() === "PUT") {
        const parts = path.split("/");
        const accountId = parts[4] ?? "acc-1";
        const threadId = parts[5] ?? "t-1";
        const key = `${accountId}:${threadId}`;
        const body = req.postDataJSON() as Record<string, unknown>;
        const prev = scopesState.get(key) ?? {
          account_id: accountId,
          thread_id: threadId,
          thread_type: threadId.startsWith("g-") ? "group" : "user",
          display_name: threadId === "g-2" ? "Product Squad" : "Lan Client",
          avatar_url: "",
          labels: [],
          mode: "copilot",
          relation_role: "client",
          pronouns_profile: "chi_em",
          allow_auto_task: true,
          task_creation_mode: "auto",
          allow_status_query: true,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        };
        const merged = {
          ...prev,
          ...body,
          account_id: accountId,
          thread_id: threadId,
        };
        scopesState.set(key, merged);
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ scope: merged }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads") {
        const filter = url.searchParams.get("filter") ?? "";
        const pin = req.headers()["x-zalo-hidden-pin"] ?? "";
        if (filter === "hidden" && pin !== "1234") {
          await route.fulfill({
            status: 403,
            contentType: "application/json",
            body: JSON.stringify({ error: "invalid pin" }),
          });
          return;
        }
        const storedScope = scopesState.get("acc-1:t-1");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            server_time_ms: Date.now(),
            threads:
              filter === "hidden"
                ? []
                : [
                    {
                      account_id: "acc-1",
                      account_label: "Work Zalo",
                      thread_id: "t-1",
                      thread_type: "user",
                      display_name: "Lan Client",
                      avatar_url: "",
                      is_my_cloud: false,
                      is_pinned: false,
                      mute_until: 0,
                      is_archived: false,
                      is_hidden: false,
                      unread_marked: false,
                      unread_count: 0,
                      auto_delete_ttl_ms: 0,
                      labels: [],
                      mode: storedScope?.mode ?? "copilot",
                      takeover_until: storedScope?.takeover_until ?? 0,
                      last_message: "Khi nào xong báo chị nhé em",
                      last_sent_at: Math.floor(Date.now() / 1000),
                      pending_approvals: 1,
                    },
                  ],
          }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/t-1" && req.method() === "GET") {
        const storedScope = scopesState.get("acc-1:t-1");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            thread: {
              account_id: "acc-1",
              account_label: "Work Zalo",
              thread_id: "t-1",
              thread_type: "user",
              display_name: "Lan Client",
              avatar_url: "",
              is_my_cloud: false,
              is_pinned: false,
              mute_until: 0,
              is_archived: false,
              is_hidden: false,
              unread_marked: false,
              unread_count: 0,
              auto_delete_ttl_ms: 0,
              labels: [],
              mode: storedScope?.mode ?? "copilot",
              takeover_until: storedScope?.takeover_until ?? 0,
              last_message: "Khi nào xong báo chị nhé em",
              last_sent_at: Math.floor(Date.now() / 1000),
              pending_approvals: 1,
            },
          }),
        });
        return;
      }

      if (path.endsWith("/messages") && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-short",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-short",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Chào em",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: Math.floor(Date.now() / 1000) - 60,
              },
              {
                id: "m-1",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-1",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Khi nào xong báo chị nhé em",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: Math.floor(Date.now() / 1000) - 30,
              },
            ],
          }),
        });
        return;
      }

      if (path.endsWith("/messages") && req.method() === "POST") {
        const body = req.postDataJSON() as { text?: string; client_msg_id?: string };
        await route.fulfill({
          status: 201,
          contentType: "application/json",
          body: JSON.stringify({
            message: {
              id: `m-sent-${Date.now()}`,
              account_id: "acc-1",
              thread_id: "t-1",
              zalo_msg_id: `zm-sent-${Date.now()}`,
              ...(body.client_msg_id ? { client_msg_id: body.client_msg_id } : {}),
              sender_uid: "u-self",
              sender_name: "You",
              msg_type: "text",
              content_text: body.text ?? "",
              media_extract: "",
              is_self: true,
              is_bot_sent: false,
              sent_at: Math.floor(Date.now() / 1000),
            },
          }),
        });
        return;
      }

      if (path.endsWith("/ai-draft") && req.method() === "POST") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            provider_id: "gemini",
            suggestions: [
              {
                id: "s1",
                label: "Concise",
                text: "Dạ 3h chiều em gửi chị ngay nhé ạ.",
              },
              {
                id: "s2",
                label: "Detailed",
                text: "Dạ em đang kiểm tra lại bản cuối, khoảng 3h chiều em gửi chị ạ.",
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/labels") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ labels: [] }),
        });
        return;
      }

      if (
        path === "/api/v1/zalo/accounts/acc-1/friends" ||
        path === "/api/v1/zalo/accounts/acc-1/friends/online"
      ) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            friends: [
              {
                user_id: "u-lan",
                zalo_name: "Lan Nguyen",
                display_name: "Lan Client",
                alias: "",
                username: "lanclient",
                phone_number: "0901234567",
                avatar_url: "",
                cover_url: "",
                gender: 2,
                dob: "",
                bio_status: "Available",
                is_friend: true,
                is_close_friend: false,
                is_blocked: false,
                is_feed_blocked: false,
                is_online: true,
                last_online_at: Math.floor(Date.now() / 1000),
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/close") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ friends: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/requests") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ requests: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            groups: [
              {
                group_id: "g-2",
                name: "Product Squad",
                description: "",
                group_type: 1,
                avatar_url: "",
                creator_uid: "1001",
                admin_uids: ["1001"],
                invite_link: "",
                invite_link_enabled: false,
                total_members: 4,
                max_members: 100,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups/invites") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ invites: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/quick-messages") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ quick_messages: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/banks") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ banks: [], accounts: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/threads/t-1/boards") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ boards: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/u-lan") {
        if (req.method() === "DELETE") {
          await route.fulfill({ status: 204, body: "" });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            contact: {
              user_id: "u-lan",
              zalo_name: "Lan Nguyen",
              display_name: "Lan Client",
              alias: "",
              username: "lanclient",
              phone_number: "0901234567",
              avatar_url: "",
              cover_url: "",
              gender: 2,
              dob: "",
              bio_status: "Available",
              is_friend: true,
              is_close_friend: false,
              is_blocked: false,
              is_feed_blocked: false,
              is_online: true,
              last_online_at: Math.floor(Date.now() / 1000),
            },
            mutual_groups: [],
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/profile") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            profile: {
              user_id: "1001",
              display_name: "Minh Nguyen",
              zalo_name: "Minh Nguyen",
              bio: "",
              dob: "",
              gender: 0,
              avatar_url: "",
              phone_number: "",
              is_business: false,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/profile/avatars") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ avatars: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/settings") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              view_birthday: 1,
              show_online_status: true,
              display_seen_status: true,
              add_friend_via_phone: true,
              add_friend_via_qr: true,
              add_friend_via_group: true,
              add_friend_via_contact: true,
              allow_message_from_stranger: true,
              allow_call_from_stranger: true,
              quick_search_by_phone: true,
              archived_chat_status: true,
              enable_quick_message: true,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/devices") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ devices: [] }),
        });
        return;
      }

      if (
        path.startsWith("/api/v1/zalo/accounts/acc-1/business/products/") &&
        req.method() === "DELETE"
      ) {
        const catalogId = url.searchParams.get("catalog_id");
        expect(catalogId).toBeTruthy();
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/business") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            is_business: false,
            auto_replies: [],
            catalogs: [],
            products: [],
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/ai" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ providers: providersState }),
        });
        return;
      }

      if (path === "/api/v1/settings/ai" && req.method() === "POST") {
        const body = req.postDataJSON() as {
          display_name: string;
          base_url: string;
          triage_model: string;
          reasoner_model: string;
          embedding_model?: string;
          api_key?: string;
          enabled: boolean;
          is_default: boolean;
        };
        if (body.is_default) {
          for (const p of providersState) p.is_default = false;
        }
        const created = {
          id: `compat-${providersState.length + 1}`,
          provider_type: "openai_compatible",
          display_name: body.display_name,
          base_url: body.base_url,
          triage_model: body.triage_model,
          reasoner_model: body.reasoner_model,
          embedding_model: body.embedding_model ?? "",
          has_api_key: Boolean(body.api_key),
          is_default: body.is_default,
          is_builtin: false,
          enabled: body.enabled,
        };
        providersState.push(created);
        await route.fulfill({
          status: 201,
          contentType: "application/json",
          body: JSON.stringify({ provider: created }),
        });
        return;
      }

      if (path.startsWith("/api/v1/settings/ai/") && req.method() === "PUT") {
        const id = path.split("/")[5];
        const body = req.postDataJSON() as {
          display_name?: string;
          base_url?: string;
          triage_model: string;
          reasoner_model: string;
          embedding_model?: string;
          api_key?: string;
          clear_api_key?: boolean;
          enabled: boolean;
          is_default: boolean;
        };
        if (body.is_default) {
          for (const p of providersState) p.is_default = false;
        }
        const target = providersState.find((p) => p.id === id);
        if (target) {
          if (body.display_name && !target.is_builtin) target.display_name = body.display_name;
          if (body.base_url !== undefined) target.base_url = body.base_url;
          target.triage_model = body.triage_model;
          target.reasoner_model = body.reasoner_model;
          if (body.embedding_model !== undefined) target.embedding_model = body.embedding_model;
          if (body.clear_api_key) target.has_api_key = false;
          else if (body.api_key) target.has_api_key = true;
          target.enabled = body.enabled;
          target.is_default = body.is_default;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ provider: target }),
        });
        return;
      }

      if (path.startsWith("/api/v1/settings/ai/") && req.method() === "DELETE") {
        const id = path.split("/")[5];
        const idx = providersState.findIndex((p) => p.id === id);
        if (idx >= 0) providersState.splice(idx, 1);
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (path === "/api/v1/settings/chat" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              block_seen: false,
              block_typing: false,
              block_delivered: false,
              preserve_recalled: true,
              enter_to_send: true,
              show_link_previews: true,
              updated_at: 0,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/chat" && req.method() === "PUT") {
        const body = req.postDataJSON() as Record<string, unknown>;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              block_seen: false,
              block_typing: false,
              block_delivered: false,
              preserve_recalled: true,
              enter_to_send: true,
              show_link_previews: true,
              ...body,
              updated_at: Math.floor(Date.now() / 1000),
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/storage" && (req.method() === "GET" || req.method() === "PUT")) {
        const body = req.method() === "PUT" ? (req.postDataJSON() as Record<string, unknown>) : {};
        const reqSettings =
          body.settings && typeof body.settings === "object"
            ? (body.settings as Record<string, unknown>)
            : {};
        const reqAntiRecall =
          body.anti_recall && typeof body.anti_recall === "object"
            ? (body.anti_recall as Record<string, unknown>)
            : {};
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              ram_cache_enabled: true,
              ram_cache_max_mb: 48,
              ram_cache_max_object_mb: 2,
              ram_cache_ttl_minutes: 15,
              media_archive_enabled: true,
              media_archive_mode: "recall_window",
              rolling_window_hours: 48,
              media_quota_mb: 2048,
              local_hot_cache_mb: 512,
              evict_high_watermark_pct: 85,
              evict_low_watermark_pct: 70,
              max_image_mb: 15,
              max_voice_mb: 16,
              max_video_mb: 50,
              max_file_mb: 25,
              image_retention_days: 30,
              video_retention_days: 7,
              voice_retention_days: 30,
              file_retention_days: 14,
              sticker_retention_days: 90,
              recalled_media_retention_days: 0,
              protect_pinned_media: true,
              protect_recalled_media: true,
              message_retention_days: 0,
              deleted_message_purge_days: 7,
              approval_history_retention_days: 30,
              audit_log_retention_days: 90,
              auto_cleanup_enabled: true,
              auto_cleanup_interval_hours: 6,
              last_cleanup_at: 0,
              updated_at: 0,
              ...reqSettings,
            },
            anti_recall: {
              account_id: "*",
              enabled: true,
              archive_media: true,
              notify_via_bot: false,
              updated_at: 0,
              ...reqAntiRecall,
            },
            stats: {
              ram_cache: {
                enabled: true,
                used_bytes: 1048576,
                max_bytes: 50331648,
                max_object_bytes: 2097152,
                entries: 3,
                hits: 12,
                misses: 2,
              },
              media_categories: {
                images: { count: 2, bytes: 204800 },
                videos: { count: 0, bytes: 0 },
                voices: { count: 1, bytes: 65536 },
                files: { count: 0, bytes: 0 },
                stickers: { count: 1, bytes: 16384 },
                thumbs: { count: 1, bytes: 8192 },
                recalled_pinned: { count: 1, bytes: 102400 },
              },
              total_media_bytes: 294912,
              quota_bytes: 2147483648,
              local_hot_cache_bytes: 294912,
              db_bytes: 524288,
              r2_snapshot_limit_bytes: 536870912,
              message_count: 14,
              recalled_count: 1,
              recent_runs: [],
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/storage/cleanup" && req.method() === "POST") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            result: {
              dry_run: true,
              trigger: "manual_ui",
              files_removed: 0,
              rows_removed: 0,
              bytes_freed: 0,
              files_to_remove: 0,
              rows_to_remove: 0,
              bytes_to_free: 0,
              duration_ms: 4,
              category_breakdown: {},
            },
            stats: {
              ram_cache: {
                enabled: true,
                used_bytes: 0,
                max_bytes: 50331648,
                max_object_bytes: 2097152,
                entries: 0,
                hits: 12,
                misses: 2,
              },
              media_categories: {},
              total_media_bytes: 0,
              quota_bytes: 2147483648,
              local_hot_cache_bytes: 0,
              db_bytes: 524288,
              r2_snapshot_limit_bytes: 536870912,
              message_count: 14,
              recalled_count: 1,
              recent_runs: [],
            },
          }),
        });
        return;
      }

      if (path.startsWith("/api/v1/approvals/") && path.endsWith("/approve")) {
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([]),
      });
    });

    await page.goto("/");

    // Setup view rendered + Turnstile loaded under Trusted Types + canonical Muoi credit
    await expect(page.getByRole("heading", { name: "Set up Vazy" })).toBeVisible();
    await expect(page.locator('[data-slot="turnstile-widget"]')).toBeVisible();
    await expect(page.locator('footer a[href="https://muoi.net"]')).toBeVisible();

    // WCAG 2.2 AA Axe scan on Auth/Setup view
    const setupAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(setupAxe.violations).toEqual([]);

    // Switch language EN -> VI and back
    await page.getByRole("button", { name: /Switch language/i }).click();
    await expect(page.getByRole("heading", { name: "Thiết lập Vazy" })).toBeVisible();
    await expect(page.getByText("Một sản phẩm của")).toBeVisible();
    await page.getByRole("button", { name: /Chuyển ngôn ngữ/i }).click();
    await expect(page.getByRole("heading", { name: "Set up Vazy" })).toBeVisible();
    await expect(page.getByText("A product by")).toBeVisible();

    // Submit setup
    await page.getByLabel("Username").fill("admin");
    await page.getByLabel("Display name").fill("Owner");
    await page.getByLabel("Password").fill("VeryStrongPassword123!");
    await page.getByRole("button", { name: "Create account" }).click();

    // Should enter Inbox workspace with AppShell Muoi credit footer
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    await expect(page.getByText("Khi nào xong báo chị nhé em").first()).toBeVisible();
    await expect(
      page.locator('footer[data-slot="app-shell-footer-credit"] a[href="https://muoi.net"]'),
    ).toBeVisible();

    // Verify natural message bubble wrapping: short Vietnamese bubble stays on 1 single line on all viewports
    const shortBubbleBox = await page
      .locator('[data-slot="bubble-content"]', { hasText: "Chào em" })
      .first()
      .boundingBox();
    expect(shortBubbleBox).not.toBeNull();
    expect(shortBubbleBox!.height).toBeLessThan(52);

    const mediumBubbleBox = await page
      .locator('[data-slot="bubble-content"]', { hasText: "Khi nào xong báo chị nhé em" })
      .first()
      .boundingBox();
    expect(mediumBubbleBox).not.toBeNull();
    if ((page.viewportSize()?.width ?? 1280) >= 1024) {
      expect(mediumBubbleBox!.height).toBeLessThan(52);
    }

    // Direct AI mode switcher in Inbox header (Copilot -> Autonomous -> Copilot)
    const aiModeSelect = page.getByRole("combobox", { name: "AI mode" });
    await expect(aiModeSelect).toBeVisible();
    await aiModeSelect.click();
    await page.getByRole("option", { name: "Autonomous" }).click();
    await expect(aiModeSelect).toContainText("Autonomous");
    await aiModeSelect.click();
    await page.getByRole("option", { name: "Copilot" }).click();
    await expect(aiModeSelect).toContainText("Copilot");

    // On-demand AI Copilot reply suggestions directly inside Inbox
    await page.getByRole("button", { name: "AI reply suggestions" }).last().click();
    await expect(page.getByText("Dạ 3h chiều em gửi chị ngay nhé ạ.")).toBeVisible();
    await expect(
      page.getByText("Dạ em đang kiểm tra lại bản cuối, khoảng 3h chiều em gửi chị ạ."),
    ).toBeVisible();

    // WCAG 2.2 AA Axe scan while Copilot suggestions dock is open
    const axeCopilotResults = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeCopilotResults.violations).toEqual([]);

    // Pick a suggestion into composer, then send the other suggestion directly with 1 click
    await page.getByRole("button", { name: "Use", exact: true }).first().click();
    const composerBox = page.getByRole("textbox", { name: "Write a message…" });
    await expect(composerBox).toHaveValue("Dạ 3h chiều em gửi chị ngay nhé ạ.");
    await composerBox.fill("");
    await page.getByRole("button", { name: "Send now", exact: true }).nth(1).click();
    await expect(
      page.locator('[data-slot="bubble-content"]', {
        hasText: "Dạ em đang kiểm tra lại bản cuối, khoảng 3h chiều em gửi chị ạ.",
      }),
    ).toBeVisible();

    // Mic recording is disabled by default when allow_mic_recording === false
    await expect(page.getByRole("button", { name: "Record voice" })).toBeHidden();

    // Toggle Info Drawer (3-pane on desktop, Sheet on mobile)
    const toggleInfoBtn = page.getByRole("button", { name: "Toggle details panel" });
    await toggleInfoBtn.click();
    await expect(page.getByText("Mutual groups").first()).toBeVisible();
    const infoSheetClose = page.locator('[data-slot="sheet-close"]').first();
    if (await infoSheetClose.isVisible()) {
      await infoSheetClose.click();
    } else {
      await toggleInfoBtn.click();
    }

    // Test Hidden Chat PIN modal & assert zero localStorage/sessionStorage PIN persistence
    const mobileConvBtn = page.getByRole("button", { name: "Conversations", exact: true }).first();
    if (await mobileConvBtn.isVisible()) {
      await mobileConvBtn.click();
    }
    await page.getByRole("button", { name: "Hidden", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Hidden chats PIN" })).toBeVisible();
    await page.getByPlaceholder("4-digit PIN").fill("1234");
    await page.getByRole("button", { name: "Unlock", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Hidden chats PIN" })).toBeHidden();

    const persistedPinFound = await page.evaluate(() => {
      const checkStorage = (st: Storage) => {
        for (let i = 0; i < st.length; i += 1) {
          const k = st.key(i) ?? "";
          const v = st.getItem(k) ?? "";
          if (k.toLowerCase().includes("pin") || v.includes("1234")) return true;
        }
        return false;
      };
      return checkStorage(window.localStorage) || checkStorage(window.sessionStorage);
    });
    expect(persistedPinFound).toBe(false);

    await page.getByRole("button", { name: "All", exact: true }).first().click();
    const mobileRailClose = page
      .locator('[data-slot="drawer-close"], [data-slot="sheet-close"]')
      .first();
    if (await mobileRailClose.isVisible()) {
      await mobileRailClose.click();
      await expect(mobileRailClose).toBeHidden();
    }

    // Pause AI (30m) and resume AI directly from the Inbox header toggle (only 1 Resume AI button, never duplicated)
    const chatSettingsBtn = page.getByRole("button", { name: "Chat settings" });
    await expect(chatSettingsBtn).toBeVisible();
    const pauseAiBtn = page.getByRole("button", { name: "Pause AI (30m)" });
    await expect(pauseAiBtn).toBeVisible();
    await pauseAiBtn.click();
    await expect(page.getByText("AI paused", { exact: true })).toBeVisible();
    await expect(page.getByText(/AI replies paused until/)).toBeVisible();
    const resumeAiButtons = page.getByRole("button", { name: "Resume AI" });
    await expect(resumeAiButtons).toHaveCount(1);
    const resumeAiBtn = resumeAiButtons.first();
    await expect(resumeAiBtn).toBeVisible();

    // WCAG 2.2 AA Axe scan on Inbox (paused state)
    const axePausedResults = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axePausedResults.violations).toEqual([]);

    await resumeAiBtn.click();
    await expect(page.getByText("AI paused", { exact: true })).toBeHidden();
    await expect(page.getByText(/AI replies paused until/)).toBeHidden();
    await expect(pauseAiBtn).toBeVisible();

    // WCAG 2.2 AA Axe scan on Inbox
    const axeResults = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeResults.violations).toEqual([]);

    const navigateTo = async (label: string, expectedHeading: string) => {
      const trigger = page.locator('[data-sidebar="trigger"]');
      const mobileSheet = page.locator('[data-mobile="true"]');
      const navBtn = page
        .getByRole("button", { name: new RegExp(`^${label}(?:\\s|$)`) })
        .first();
      if (await mobileSheet.isVisible()) {
        await expect(mobileSheet).toBeHidden();
      }
      if (!(await navBtn.isVisible())) {
        await trigger.click();
        await expect(navBtn).toBeVisible();
      }
      await navBtn.click();
      await expect(page.getByRole("heading", { name: expectedHeading })).toBeVisible();
    };

    await navigateTo("Contacts", "Contacts & Groups");
    await expect(page.getByText("Lan Client")).toBeVisible();
    await page.getByRole("tab", { name: /Requests/i }).click();
    await page.getByRole("tab", { name: /Find people/i }).click();
    await page.getByRole("tab", { name: /Groups/i }).click();
    await expect(page.getByText("Product Squad")).toBeVisible();
    const contactsAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(contactsAxe.violations).toEqual([]);

    await navigateTo("Approvals", "Approvals");
    await expect(page.getByText("#A7K2")).toBeVisible();
    await page.getByRole("button", { name: "Approve & send" }).click();
    await expect(page.getByText("All caught up")).toBeVisible();

    await navigateTo("Tasks", "Tasks");
    await navigateTo("Scopes", "Scopes & Personas");
    const groupCheckbox = page.getByRole("checkbox", {
      name: "Allow reading messages in Product Squad",
    });
    await expect(groupCheckbox).not.toBeChecked();
    await groupCheckbox.click();
    await expect(groupCheckbox).toBeChecked();

    // Exercise Guided Setup Questionnaire wizard + WCAG 2.2 AA check
    await page.getByRole("button", { name: "Quick setup for Lan Client" }).click();
    await expect(page.getByRole("heading", { name: "Quick reply setup" })).toBeVisible();
    await expect(page.getByText("Step 1 of 4")).toBeVisible();
    const wizardAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(wizardAxe.violations).toEqual([]);
    await page.getByRole("button", { name: "Next" }).click();
    await expect(page.getByText("Step 2 of 4")).toBeVisible();
    await page.getByRole("button", { name: "Next" }).click();
    await expect(page.getByText("Step 3 of 4")).toBeVisible();
    await page.getByRole("radio", { name: /Concise & professional/i }).check();
    await page.getByRole("button", { name: "Next" }).click();
    await expect(page.getByText("Step 4 of 4")).toBeVisible();
    await page.getByRole("textbox", { name: "Custom instructions" }).fill("Keep updates crisp.");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(page.getByRole("heading", { name: "Quick reply setup" })).toBeHidden();

    const scopesAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(scopesAxe.violations).toEqual([]);
    await navigateTo("Connections", "Connections");

    // Verify account management table, edit account, sign out Zalo, and cards view
    await expect(page.getByRole("table")).toBeVisible();
    await expect(page.getByText("Work Zalo")).toBeVisible();
    await page.getByRole("button", { name: "Edit" }).first().click();
    await expect(page.getByRole("heading", { name: "Edit Zalo account" })).toBeVisible();
    await page.getByLabel("Account name").fill("Work Primary");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(page.getByText("Work Primary")).toBeVisible();

    // Open 6-tab Zalo Account Settings sheet while account is connected & verify WCAG 2.2 AA
    await page.getByRole("button", { name: "Account settings" }).first().click();
    await expect(page.getByRole("heading", { name: "Zalo account settings" })).toBeVisible();
    await page.getByRole("tab", { name: "Privacy" }).click();
    await page.getByRole("tab", { name: "Devices" }).click();
    await page.getByRole("tab", { name: "Labels" }).click();
    await page.getByRole("tab", { name: "Quick replies" }).click();
    await page.getByRole("tab", { name: "Banks & Business" }).click();
    const zaloSettingsAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(zaloSettingsAxe.violations).toEqual([]);
    await page.getByRole("button", { name: "Close" }).first().click();
    await expect(page.getByRole("heading", { name: "Zalo account settings" })).toBeHidden();

    await page.getByRole("button", { name: "Actions for Work Primary" }).click();
    await page.getByRole("menuitem", { name: "Sign out Zalo" }).click();
    await expect(page.getByRole("heading", { name: "Sign out Work Primary?" })).toBeVisible();
    await page.getByRole("button", { name: "Sign out Zalo" }).click();
    await expect(page.getByText("Signed out", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Scan QR" })).toBeVisible();

    // Switch to Cards view and back to Table view
    await page.getByRole("button", { name: "Cards" }).click();
    await expect(page.getByText("Work Primary")).toBeVisible();
    await page.getByRole("button", { name: "Table" }).click();
    await expect(page.getByRole("table")).toBeVisible();

    const connectionsAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(connectionsAxe.violations).toEqual([]);

    await navigateTo("Assistant", "Assistant & Knowledge");
    await navigateTo("Settings", "Settings");
    await expect(page.getByRole("table")).toBeVisible();
    await expect(page.getByText("Google Gemini")).toBeVisible();

    // Add a custom OpenAI-compatible provider with custom endpoint
    await page.getByRole("button", { name: "Add custom endpoint" }).click();
    await expect(page.getByRole("heading", { name: "Add OpenAI-compatible provider" })).toBeVisible();
    await page.getByRole("button", { name: "OpenRouter" }).click();
    await page.getByRole("button", { name: "Create" }).click();
    await expect(page.getByText("https://openrouter.ai/api/v1")).toBeVisible();

    // Delete the custom OpenAI-compatible provider
    await page.getByRole("button", { name: "Actions for OpenRouter" }).click();
    await page.getByRole("menuitem", { name: "Delete provider" }).click();
    await expect(page.getByRole("heading", { name: "Delete OpenRouter?" })).toBeVisible();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await expect(page.locator('[data-slot="alert-dialog-content"]')).toHaveCount(0);
    await expect(page.getByText("https://openrouter.ai/api/v1")).toBeHidden();

    const settingsAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(settingsAxe.violations).toEqual([]);

    await page.getByRole("tab", { name: "Storage & Cache" }).click();
    await expect(page.getByText("Storage overview")).toBeVisible();
    const storageAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(storageAxe.violations).toEqual([]);

    // Open global Command Palette via header trigger, verify WCAG 2.2 AA, and jump to Approvals
    await page.getByRole("button", { name: "Quick jump" }).click();
    const commandSearch = page.getByPlaceholder("Jump to a view, account, or action…");
    await expect(commandSearch).toBeVisible();
    const commandAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(commandAxe.violations).toEqual([]);
    await commandSearch.fill("Approvals");
    await page.locator('[data-slot="command-item"]').filter({ hasText: "Approvals" }).first().click();
    await expect(commandSearch).toBeHidden();
    await expect(page.getByRole("heading", { name: "Approvals" })).toBeVisible();

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("personal-chat InfoDrawer assistant settings save, WS refresh resilience, fail-closed retry, reload persistence, and task followup", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    let failNextScopeGet = true;
    let lastThreadText = "Chị gửi báo giá giúp em nhé";
    const queuedSseEvents: Array<Record<string, unknown>> = [];
    let sseSeq = 1;
    const sendRealtimeEvent = (ev: Record<string, unknown>) => {
      queuedSseEvents.push({ seq: sseSeq++, ...ev });
    };
    const capturedScopePutPayloads: Array<Record<string, unknown>> = [];

    const scopesState = new Map<string, Record<string, unknown>>([
      [
        "acc-1:t-1",
        {
          account_id: "acc-1",
          thread_id: "t-1",
          thread_type: "user",
          display_name: "Lan Client",
          avatar_url: "",
          labels: [],
          mode: "copilot",
          relation_role: "client",
          pronouns_profile: "chi_em",
          allow_auto_task: true,
          task_creation_mode: "auto",
          allow_status_query: true,
          confidence_threshold: 0.85,
          takeover_until: 0,
          quiet_hours: null,
          custom_prompt: "Initial prompt",
          reply_tone: "natural",
          reply_language: "auto",
          reply_length: "medium",
          quote_reply: true,
          group_reply_policy: "all",
          takeover_cooldown_minutes: 30,
        },
      ],
    ]);

    const tasksState: Array<Record<string, unknown>> = [
      {
        id: "task-1",
        account_id: "acc-1",
        account_label: "Work Zalo",
        title: "Send Q2 invoice",
        description: "Follow up on client invoice",
        status: "in_progress",
        progress_pct: 25,
        priority: "high",
        requester_uid: "u-lan",
        assignee_uid: "1001",
        source_thread_id: "t-1",
        source_thread_name: "Lan Client",
        visibility: "private",
        zalo_reminder_id: "",
        due_at: Math.floor(Date.now() / 1000) + 3600,
        updated_at: Math.floor(Date.now() / 1000) - 3600,
        last_followup_at: 0,
        followup_count: 0,
      },
    ];

    let fullThreadsRefetchCount = 0;

    await page.route("http://127.0.0.1:4173/**", async (route) => {
      if (route.request().resourceType() === "document") {
        const response = await route.fetch();
        await route.fulfill({
          response,
          headers: {
            ...response.headers(),
            "content-security-policy": STRICT_CSP,
            "permissions-policy": "camera=(), geolocation=(), microphone=()",
          },
        });
        return;
      }
      await route.continue();
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        const frames = ['event: ready\ndata: {"epoch":"e-app-2","latest_seq":0}\n\n'];
        while (queuedSseEvents.length > 0) {
          const ev = queuedSseEvents.shift()!;
          frames.push(`id: ${String(ev.seq)}\ndata: ${JSON.stringify(ev)}\n\n`);
        }
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: frames.join(""),
        });
        return;
      }

      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "",
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            accounts: [
              {
                id: "acc-1",
                zalo_uid: "1001",
                label: "Work Zalo",
                color_tag: "blue",
                display_name: "Minh Nguyen",
                avatar_url: "",
                has_proxy: false,
                has_session: true,
                status: "connected",
                last_error: "",
                enabled: true,
                last_connected_at: Math.floor(Date.now() / 1000) - 60,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/approvals") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ approvals: [] }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads") {
        if (!url.searchParams.has("updated_after")) {
          fullThreadsRefetchCount += 1;
        }
        const storedScope = scopesState.get("acc-1:t-1");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            threads: [
              {
                account_id: "acc-1",
                account_label: "Work Zalo",
                thread_id: "t-1",
                thread_type: "user",
                display_name: "Lan Client",
                avatar_url: "",
                is_my_cloud: false,
                is_pinned: false,
                mute_until: 0,
                is_archived: false,
                is_hidden: false,
                unread_marked: false,
                unread_count: 0,
                auto_delete_ttl_ms: 0,
                labels: ["crm-vip-label"],
                mode: storedScope?.mode ?? "copilot",
                takeover_until: storedScope?.takeover_until ?? 0,
                last_message: lastThreadText,
                last_sent_at: Math.floor(Date.now() / 1000),
                pending_approvals: 0,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/t-1") {
        const storedScope = scopesState.get("acc-1:t-1");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            thread: {
              account_id: "acc-1",
              account_label: "Work Zalo",
              thread_id: "t-1",
              thread_type: "user",
              display_name: "Lan Client",
              avatar_url: "",
              is_my_cloud: false,
              is_pinned: false,
              mute_until: 0,
              is_archived: false,
              is_hidden: false,
              unread_marked: false,
              unread_count: 0,
              auto_delete_ttl_ms: 0,
              labels: ["crm-vip-label"],
              mode: storedScope?.mode ?? "copilot",
              takeover_until: storedScope?.takeover_until ?? 0,
              last_message: lastThreadText,
              last_sent_at: Math.floor(Date.now() / 1000),
              pending_approvals: 0,
            },
          }),
        });
        return;
      }

      if (path.endsWith("/messages") && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-1",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-1",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: lastThreadText,
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: Math.floor(Date.now() / 1000) - 30,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/scopes" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ scopes: Array.from(scopesState.values()) }),
        });
        return;
      }

      if (path === "/api/v1/scopes/acc-1/t-1" && req.method() === "GET") {
        if (failNextScopeGet) {
          failNextScopeGet = false;
          await route.fulfill({
            status: 500,
            contentType: "application/json",
            body: JSON.stringify({ error: { code: "scope_read_failed", message: "Temporary read failure" } }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ found: true, scope: scopesState.get("acc-1:t-1") }),
        });
        return;
      }

      if (path === "/api/v1/scopes/acc-1/t-1" && req.method() === "PUT") {
        const body = req.postDataJSON() as Record<string, unknown>;
        capturedScopePutPayloads.push(body);
        const merged = {
          ...scopesState.get("acc-1:t-1"),
          ...body,
          account_id: "acc-1",
          thread_id: "t-1",
        };
        scopesState.set("acc-1:t-1", merged);
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ scope: merged }),
        });
        return;
      }

      if (path === "/api/v1/tasks" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ tasks: tasksState }),
        });
        return;
      }

      if (path === "/api/v1/tasks/task-1" && req.method() === "PATCH") {
        const body = req.postDataJSON() as Record<string, unknown>;
        Object.assign(tasksState[0]!, body, { updated_at: Math.floor(Date.now() / 1000) });
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ task: tasksState[0] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/labels") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ labels: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/friends" || path === "/api/v1/zalo/accounts/acc-1/friends/online") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ friends: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/threads/t-1/boards") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ boards: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/friends/t-1" || path === "/api/v1/zalo/accounts/acc-1/friends/u-lan") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            contact: {
              user_id: "t-1",
              zalo_name: "Lan Nguyen",
              display_name: "Lan Client",
              alias: "",
              username: "lanclient",
              phone_number: "",
              avatar_url: "",
              cover_url: "",
              gender: 2,
              dob: "",
              bio_status: "",
              is_friend: true,
              is_close_friend: false,
              is_blocked: false,
              is_feed_blocked: false,
              is_online: true,
              last_online_at: Math.floor(Date.now() / 1000),
            },
            mutual_groups: [],
          }),
        });
        return;
      }
      if (path === "/api/v1/settings/chat") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              block_seen: false,
              block_typing: false,
              block_delivered: false,
              preserve_recalled: true,
              enter_to_send: true,
              show_link_previews: true,
              updated_at: 0,
            },
          }),
        });
        return;
      }

      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify([]) });
    });

    await page.goto("/inbox");
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    await expect(page.getByText(lastThreadText).first()).toBeVisible();

    const openPersonalAiTab = async () => {
      const assistantTab = page.getByRole("tab", { name: "Assistant" });
      if (!(await assistantTab.isVisible())) {
        await page.getByRole("button", { name: "Toggle details panel" }).click();
      }
      await expect(assistantTab).toBeVisible();
      await assistantTab.click();
    };

    // 1. Fail-closed load error + Retry
    await openPersonalAiTab();
    await expect(page.getByText("Temporary read failure")).toBeVisible();
    const saveBtn = page.getByRole("button", { name: "Save settings" });
    await expect(saveBtn).toBeDisabled();
    await page.getByRole("button", { name: "Retry" }).click();
    await expect(page.getByText("Temporary read failure")).toBeHidden();
    expect(consoleErrors).toEqual([
      "Failed to load resource: the server responded with a status of 500 (Internal Server Error)",
    ]);
    consoleErrors.length = 0;

    // Verify loaded server state
    const promptInput = page.getByLabel("Extra instructions for this conversation");
    await expect(promptInput).toHaveValue("Initial prompt");
    const autoTaskRadio = page.getByRole("radio", { name: /Create task automatically/ });
    const confirmTaskRadio = page.getByRole("radio", { name: /Ask my confirmation first/ });
    await expect(autoTaskRadio).toBeChecked();

    // 2. Edit personal-chat assistant settings + toggle task_creation_mode -> confirm + task_confirm_by -> requester
    await promptInput.fill("Prefer direct answers without emojis.");
    await confirmTaskRadio.click();
    await expect(confirmTaskRadio).toBeChecked();
    const requesterConfirmRadio = page.getByRole("radio", { name: /Task requester/ });
    const assigneeConfirmRadio = page.getByRole("radio", { name: /Task assignee \(Me\)/ });
    await expect(assigneeConfirmRadio).toBeChecked();
    await requesterConfirmRadio.click();
    await expect(requesterConfirmRadio).toBeChecked();
    await expect(saveBtn).toBeEnabled();

    // Toggling the details panel closed and open on desktop preserves unsaved edits & enabled Save button
    if ((page.viewportSize()?.width ?? 0) >= 1280) {
      const toggleBtn = page.getByRole("button", { name: "Toggle details panel" });
      await toggleBtn.click();
      await expect(promptInput).toBeHidden();
      await toggleBtn.click();
      await expect(promptInput).toBeVisible();
      await expect(promptInput).toHaveValue("Prefer direct answers without emojis.");
      await expect(confirmTaskRadio).toBeChecked();
      await expect(saveBtn).toBeEnabled();
    }

    // 3. Simulate background realtime single-thread refresh & message burst; unsaved edits MUST survive without full threads refetch!
    lastThreadText = "Alo em xem giúp chị nhé";
    const beforeFullRefetches = fullThreadsRefetchCount;
    const singleThreadRefreshPromise = page.waitForResponse(
      (res) => res.url().endsWith("/api/v1/inbox/threads/acc-1/t-1") && res.status() === 200,
    );
    sendRealtimeEvent({
      type: "zalo.conversation_updated",
      account_id: "acc-1",
      timestamp: Date.now(),
      payload: { account_id: "acc-1", thread_id: "t-1", action: "message" },
    });
    await singleThreadRefreshPromise;
    expect(fullThreadsRefetchCount).toBe(beforeFullRefetches);
    if ((page.viewportSize()?.width ?? 0) >= 1024) {
      await expect(page.getByText(lastThreadText).first()).toBeVisible();
    }
    await expect(promptInput).toHaveValue("Prefer direct answers without emojis.");
    await expect(confirmTaskRadio).toBeChecked();
    await expect(saveBtn).toBeEnabled();

    // 4. Save settings & verify full merged payload + clean labels + dirty reset
    await saveBtn.click();
    await expect.poll(() => capturedScopePutPayloads.length).toBe(1);
    expect(capturedScopePutPayloads[0]).toMatchObject({
      custom_prompt: "Prefer direct answers without emojis.",
      task_creation_mode: "confirm",
      task_confirm_by: "requester",
      labels: [],
      allow_auto_task: true,
    });
    await expect(saveBtn).toBeDisabled();

    // 5. Reload page and verify persisted state survives full reload
    await page.reload();
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    await openPersonalAiTab();
    await expect(page.getByLabel("Extra instructions for this conversation")).toHaveValue(
      "Prefer direct answers without emojis.",
    );
    await expect(page.getByRole("radio", { name: /Ask my confirmation first/ })).toBeChecked();
    await expect(page.getByRole("radio", { name: /Task requester/ })).toBeChecked();

    const drawerAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(drawerAxe.violations).toEqual([]);

    // Close mobile sheet if open before checking toast & Tasks view
    const closeSheetBtn = page.locator('[data-slot="sheet-close"]').first();
    if (await closeSheetBtn.isVisible()) {
      await closeSheetBtn.click();
      await expect(closeSheetBtn).toBeHidden();
    }

    // 6. Emit task.followup realtime event and verify owner toast + TasksView follow-up badge & quick update
    tasksState[0]!.followup_count = 1;
    tasksState[0]!.last_followup_at = Math.floor(Date.now() / 1000);
    sendRealtimeEvent({
      type: "task.followup",
      account_id: "acc-1",
      timestamp: Date.now(),
      payload: {
        task: tasksState[0],
        message: "Progress check-in: Send Q2 invoice",
      },
    });
    await expect(page.getByText("Progress check-in: Send Q2 invoice")).toBeVisible();
    await page.getByRole("button", { name: "View task" }).click();
    await expect(page.getByRole("heading", { name: "Tasks" })).toBeVisible();
    await expect(page.getByText("Check-in #1")).toBeVisible();

    const tasksAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(tasksAxe.violations).toEqual([]);

    await page.getByRole("button", { name: "Actions for Send Q2 invoice" }).click();
    const quickProgressTrigger = page.getByRole("menuitem", { name: "Quick progress" });
    await quickProgressTrigger.hover();
    await quickProgressTrigger.click();
    await page.getByRole("menuitem", { name: "50%" }).click();
    await expect(page.getByText("50%").first()).toBeVisible();

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("group InfoDrawer disables auto-save for disappearing messages and group settings, preserves drafts across WS refreshes, and saves on explicit submit", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    const queuedGroupSseEvents: Array<Record<string, unknown>> = [];
    let groupSseSeq = 1;
    const sendGroupRealtimeEvent = (ev: Record<string, unknown>) => {
      queuedGroupSseEvents.push({ seq: groupSseSeq++, ...ev });
    };
    let lastGroupText = "Team sync at 3pm";
    let serverAutoDeleteTtlMs = 0;
    const capturedAutoDeletePayloads: Array<Record<string, unknown>> = [];
    const capturedGroupPatchPayloads: Array<Record<string, unknown>> = [];

    let groupSettingsState: Record<string, boolean> = {
      block_name: false,
      sign_admin_msg: false,
      add_member_only: false,
      set_topic_only: false,
      enable_msg_history: true,
      join_appr: false,
      lock_create_post: false,
      lock_create_poll: false,
      lock_send_msg: false,
    };

    const makeGroupPayload = (includeMembers = true) => ({
      account_id: "acc-1",
      group_id: "g-1",
      name: "Ops Engineering",
      avatar_url: "",
      description: "",
      group_type: 1,
      creator_uid: "1001",
      admin_uids: ["1001"],
      settings: { ...groupSettingsState },
      invite_link: includeMembers ? "https://zalo.me/g/opseng" : "",
      invite_link_enabled: includeMembers,
      total_members: 2,
      max_members: 200,
      global_id: "gg-1",
      ...(includeMembers
        ? {
            members: [
              {
                user_id: "1001",
                role: "owner",
                display_name: "Minh Nguyen",
                avatar_url: "",
              },
              {
                user_id: "2002",
                role: "member",
                display_name: "Hoa Tran",
                avatar_url: "",
              },
            ],
          }
        : {}),
    });

    let fullGroupThreadsRefetchCount = 0;

    await page.route("http://127.0.0.1:4173/**", async (route) => {
      if (route.request().resourceType() === "document") {
        const response = await route.fetch();
        await route.fulfill({
          response,
          headers: {
            ...response.headers(),
            "content-security-policy": STRICT_CSP,
            "permissions-policy": "camera=(), geolocation=(), microphone=()",
          },
        });
        return;
      }
      await route.continue();
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        const frames = ['event: ready\ndata: {"epoch":"e-app-3","latest_seq":0}\n\n'];
        while (queuedGroupSseEvents.length > 0) {
          const ev = queuedGroupSseEvents.shift()!;
          frames.push(`id: ${String(ev.seq)}\ndata: ${JSON.stringify(ev)}\n\n`);
        }
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: frames.join(""),
        });
        return;
      }

      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "",
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            accounts: [
              {
                id: "acc-1",
                zalo_uid: "1001",
                label: "Work Zalo",
                color_tag: "blue",
                display_name: "Minh Nguyen",
                avatar_url: "",
                has_proxy: false,
                has_session: true,
                status: "connected",
                last_error: "",
                enabled: true,
                last_connected_at: Math.floor(Date.now() / 1000) - 60,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/approvals") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ approvals: [] }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads") {
        fullGroupThreadsRefetchCount += 1;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            threads: [
              {
                account_id: "acc-1",
                account_label: "Work Zalo",
                thread_id: "g-1",
                thread_type: "group",
                display_name: "Ops Engineering",
                avatar_url: "",
                is_my_cloud: false,
                is_pinned: false,
                mute_until: 0,
                is_archived: false,
                is_hidden: false,
                unread_marked: false,
                unread_count: 0,
                auto_delete_ttl_ms: serverAutoDeleteTtlMs,
                labels: [],
                mode: "observe",
                takeover_until: 0,
                last_message: lastGroupText,
                last_sent_at: Math.floor(Date.now() / 1000),
                pending_approvals: 0,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/g-1") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            thread: {
              account_id: "acc-1",
              account_label: "Work Zalo",
              thread_id: "g-1",
              thread_type: "group",
              display_name: "Ops Engineering",
              avatar_url: "",
              is_my_cloud: false,
              is_pinned: false,
              mute_until: 0,
              is_archived: false,
              is_hidden: false,
              unread_marked: false,
              unread_count: 0,
              auto_delete_ttl_ms: serverAutoDeleteTtlMs,
              labels: [],
              mode: "observe",
              takeover_until: 0,
              last_message: lastGroupText,
              last_sent_at: Math.floor(Date.now() / 1000),
              pending_approvals: 0,
            },
          }),
        });
        return;
      }

      if (path.endsWith("/messages") && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "gm-1",
                account_id: "acc-1",
                thread_id: "g-1",
                zalo_msg_id: "zgm-1",
                sender_uid: "2002",
                sender_name: "Hoa Tran",
                msg_type: "text",
                content_text: lastGroupText,
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: Math.floor(Date.now() / 1000) - 20,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/scopes/acc-1/g-1" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ found: false, scope: null }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/conversations/g-1/auto-delete" && req.method() === "PUT") {
        const body = req.postDataJSON() as { ttl_ms: number };
        capturedAutoDeletePayloads.push(body);
        serverAutoDeleteTtlMs = body.ttl_ms;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups/g-1" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ group: makeGroupPayload(true) }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups/g-1" && req.method() === "PATCH") {
        const body = req.postDataJSON() as { settings?: Record<string, boolean> };
        capturedGroupPatchPayloads.push(body);
        if (body.settings) {
          groupSettingsState = { ...groupSettingsState, ...body.settings };
        }
        // Mirror real backend handleUpdateGroup response (omits members & invite link)
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ group: makeGroupPayload(false) }),
        });
        return;
      }

      if (
        path === "/api/v1/zalo/accounts/acc-1/groups/g-1/pending" ||
        path === "/api/v1/zalo/accounts/acc-1/groups/g-1/blocked"
      ) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ members: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/threads/g-1/boards") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ boards: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/labels") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ labels: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/friends" || path === "/api/v1/zalo/accounts/acc-1/friends/online") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ friends: [] }) });
        return;
      }
      if (path === "/api/v1/settings/chat") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              block_seen: false,
              block_typing: false,
              block_delivered: false,
              preserve_recalled: true,
              enter_to_send: true,
              show_link_previews: true,
              updated_at: 0,
            },
          }),
        });
        return;
      }

      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify([]) });
    });

    await page.goto("/inbox");
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    await expect(page.getByText(lastGroupText).first()).toBeVisible();

    const openInfoDrawer = async () => {
      const overviewTab = page.getByRole("tab", { name: "Overview" });
      if (!(await overviewTab.isVisible())) {
        await page.getByRole("button", { name: "Toggle details panel" }).click();
      }
      await expect(overviewTab).toBeVisible();
    };

    await openInfoDrawer();

    // 1. Disappearing messages: changing select MUST NOT auto-save
    const autoDeleteTrigger = page.getByRole("combobox", { name: "Disappearing messages" });
    const saveAutoDeleteBtn = page.getByRole("button", { name: "Save auto-delete" });
    await expect(saveAutoDeleteBtn).toBeDisabled();

    await autoDeleteTrigger.click();
    await page.getByRole("option", { name: "7 days" }).click();
    expect(capturedAutoDeletePayloads).toHaveLength(0);
    await expect(saveAutoDeleteBtn).toBeEnabled();
    await expect(page.getByText("You have unsaved changes.")).toBeVisible();

    // Cancel reverts selection without calling API
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(saveAutoDeleteBtn).toBeDisabled();
    expect(capturedAutoDeletePayloads).toHaveLength(0);

    // Select 24 hours, survive a background WS refresh, then explicitly save
    await autoDeleteTrigger.click();
    await page.getByRole("option", { name: "24 hours" }).click();
    await expect(saveAutoDeleteBtn).toBeEnabled();

    lastGroupText = "Updated sync agenda";
    const beforeGroupFullRefetches = fullGroupThreadsRefetchCount;
    const wsRefreshPromise = page.waitForResponse(
      (res) => res.url().endsWith("/api/v1/inbox/threads/acc-1/g-1") && res.status() === 200,
    );
    sendGroupRealtimeEvent({
      type: "zalo.conversation_updated",
      account_id: "acc-1",
      timestamp: Date.now(),
      payload: { account_id: "acc-1", thread_id: "g-1", action: "message" },
    });
    await wsRefreshPromise;
    expect(fullGroupThreadsRefetchCount).toBe(beforeGroupFullRefetches);
    if ((page.viewportSize()?.width ?? 0) >= 1024) {
      await expect(page.getByText(lastGroupText).first()).toBeVisible();
    }
    expect(capturedAutoDeletePayloads).toHaveLength(0);
    await expect(saveAutoDeleteBtn).toBeEnabled();

    await saveAutoDeleteBtn.click();
    await expect.poll(() => capturedAutoDeletePayloads.length).toBe(1);
    expect(capturedAutoDeletePayloads[0]).toEqual({ ttl_ms: 86_400_000 });
    await expect(saveAutoDeleteBtn).toBeDisabled();

    // 2. Group settings: toggling switches MUST NOT auto-save
    await page.getByRole("tab", { name: "Group settings" }).click();
    const saveGroupSettingsBtn = page.getByRole("button", { name: "Save group settings" });
    await expect(saveGroupSettingsBtn).toBeDisabled();

    const blockNameSwitch = page.getByRole("switch", { name: "Lock group name and avatar" });
    const joinApprSwitch = page.getByRole("switch", { name: "Require approval to join" });
    await expect(blockNameSwitch).toHaveAttribute("aria-checked", "false");
    await expect(joinApprSwitch).toHaveAttribute("aria-checked", "false");

    await blockNameSwitch.click();
    await joinApprSwitch.click();
    expect(capturedGroupPatchPayloads).toHaveLength(0);
    await expect(blockNameSwitch).toHaveAttribute("aria-checked", "true");
    await expect(joinApprSwitch).toHaveAttribute("aria-checked", "true");
    await expect(saveGroupSettingsBtn).toBeEnabled();
    await expect(page.getByText("You have unsaved changes.")).toBeVisible();

    // Cancel reverts switches without calling API
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(blockNameSwitch).toHaveAttribute("aria-checked", "false");
    await expect(joinApprSwitch).toHaveAttribute("aria-checked", "false");
    await expect(saveGroupSettingsBtn).toBeDisabled();
    expect(capturedGroupPatchPayloads).toHaveLength(0);

    // Toggle again, survive desktop drawer close/open, then save in a single PATCH
    await blockNameSwitch.click();
    await joinApprSwitch.click();
    if ((page.viewportSize()?.width ?? 0) >= 1280) {
      const toggleBtn = page.getByRole("button", { name: "Toggle details panel" });
      await toggleBtn.click();
      await expect(saveGroupSettingsBtn).toBeHidden();
      await toggleBtn.click();
      await expect(saveGroupSettingsBtn).toBeVisible();
      await expect(blockNameSwitch).toHaveAttribute("aria-checked", "true");
      await expect(joinApprSwitch).toHaveAttribute("aria-checked", "true");
      await expect(saveGroupSettingsBtn).toBeEnabled();
    }
    expect(capturedGroupPatchPayloads).toHaveLength(0);

    await saveGroupSettingsBtn.click();
    await expect.poll(() => capturedGroupPatchPayloads.length).toBe(1);
    expect(capturedGroupPatchPayloads[0]).toEqual({
      settings: {
        block_name: true,
        sign_admin_msg: false,
        add_member_only: false,
        set_topic_only: false,
        enable_msg_history: true,
        join_appr: true,
        lock_create_post: false,
        lock_create_poll: false,
        lock_send_msg: false,
        lock_view_member: false,
      },
    });
    await expect(saveGroupSettingsBtn).toBeDisabled();

    // Verify members & invite link are preserved after PATCH response omits them
    await page.getByRole("tab", { name: "Members" }).click();
    const membersPanel = page.getByRole("tabpanel", { name: "Members" });
    await expect(membersPanel.getByText("Hoa Tran")).toBeVisible();
    await expect(membersPanel.getByRole("textbox", { name: "Group link" })).toHaveValue(
      "https://zalo.me/g/opseng",
    );

    const groupDrawerAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(groupDrawerAxe.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("verifies SSE primary stream, WS failover, virtualized ThreadRail with delegated menu, O(1) push-patch, and optimistic send retry/reconcile", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    const nowMs = Date.now();
    const threadsList = Array.from({ length: 220 }, (_, i) => ({
      account_id: "acc-1",
      account_label: "Work Zalo",
      thread_id: `t-${i + 1}`,
      thread_type: "user" as const,
      display_name: i === 0 ? "Lan Client" : `Contact ${String(i + 1).padStart(3, "0")}`,
      avatar_url: "",
      is_my_cloud: false,
      is_pinned: false,
      mute_until: 0,
      is_archived: false,
      is_hidden: false,
      unread_marked: false,
      unread_count: 0,
      auto_delete_ttl_ms: 0,
      labels: [],
      mode: "copilot" as const,
      takeover_until: 0,
      last_message: i === 0 ? "Initial SSE check" : `Recent preview ${i + 1}`,
      last_sent_at: nowMs - i * 60_000,
      pending_approvals: 0,
    }));

    let fullThreadListFetchCount = 0;
    let deltaThreadListFetchCount = 0;
    let fullMessagesFetchCount = 0;
    let deltaMessagesFetchCount = 0;
    let inFlightInboxFetches = 0;
    let sseStreamRequests = 0;
    let inboxLoaded = false;
    let sseSendInbound = true;
    let sseFailoverMode = false;
    let activeWs: import("@playwright/test").WebSocketRoute | null = null;
    let sendAttemptCount = 0;
    let lastClientMsgId = "";

    await page.route("http://127.0.0.1:4173/**", async (route) => {
      if (route.request().resourceType() === "document") {
        const response = await route.fetch();
        await route.fulfill({
          response,
          headers: {
            ...response.headers(),
            "content-security-policy": STRICT_CSP,
            "permissions-policy": "camera=(), geolocation=(), microphone=()",
          },
        });
        return;
      }
      await route.continue();
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      activeWs = ws;
      ws.onMessage((msg) => {
        if (typeof msg === "string" && msg.includes('"ping"')) {
          ws.send('{"type":"pong"}');
        }
      });
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        sseStreamRequests += 1;
        if (sseFailoverMode) {
          await route.fulfill({
            status: 404,
            contentType: "application/json",
            body: JSON.stringify({ error: "sse_unavailable" }),
          });
          return;
        }
        const frames = [
          'event: ready\ndata: {"epoch":"e-sse-1","latest_seq":10}\n\n',
        ];
        if (sseSendInbound && inboxLoaded) {
          sseSendInbound = false;
          frames.push(
            `id: 11\ndata: ${JSON.stringify({
              seq: 11,
              type: "zalo.message",
              account_id: "acc-1",
              timestamp: nowMs + 1000,
              payload: {
                id: "m-sse-11",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-sse-11",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Pushed directly over SSE",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: nowMs + 1000,
              },
            })}\n\n`,
          );
        }
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: frames.join(""),
        });
        return;
      }

      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "",
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            accounts: [
              {
                id: "acc-1",
                zalo_uid: "1001",
                label: "Work Zalo",
                color_tag: "blue",
                display_name: "Minh Nguyen",
                avatar_url: "",
                has_proxy: false,
                has_session: true,
                status: "connected",
                last_error: "",
                enabled: true,
                last_connected_at: Math.floor(Date.now() / 1000) - 60,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/approvals") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ approvals: [] }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads") {
        inFlightInboxFetches += 1;
        try {
          if (url.searchParams.has("updated_after")) {
            deltaThreadListFetchCount += 1;
          } else {
            fullThreadListFetchCount += 1;
          }
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              threads: threadsList,
              next_cursor: "",
              has_more: false,
              server_time_ms: nowMs,
            }),
          });
        } finally {
          inFlightInboxFetches -= 1;
        }
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/t-1/messages" && req.method() === "GET") {
        inFlightInboxFetches += 1;
        try {
          if (url.searchParams.has("after_sent_at") || url.searchParams.has("before_sent_at")) {
            deltaMessagesFetchCount += 1;
          } else {
            fullMessagesFetchCount += 1;
          }
          inboxLoaded = true;
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              messages: [
              {
                id: "m-init-1",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-init-1",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Initial SSE check",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: nowMs - 30_000,
              },
            ],
            has_more: false,
          }),
        });
        } finally {
          inFlightInboxFetches -= 1;
        }
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/t-1/messages" && req.method() === "POST") {
        sendAttemptCount += 1;
        const body = req.postDataJSON() as { text?: string; client_msg_id?: string };
        lastClientMsgId = body.client_msg_id ?? "";
        if (sendAttemptCount === 1) {
          await route.fulfill({
            status: 500,
            contentType: "application/json",
            body: JSON.stringify({ error: { code: "send_failed", message: "Upstream timeout" } }),
          });
          return;
        }
        await route.fulfill({
          status: 201,
          contentType: "application/json",
          body: JSON.stringify({
            message: {
              id: "m-server-100",
              account_id: "acc-1",
              thread_id: "t-1",
              zalo_msg_id: "zm-server-100",
              client_msg_id: body.client_msg_id,
              sender_uid: "1001",
              sender_name: "You",
              msg_type: "text",
              content_text: body.text ?? "",
              media_extract: "",
              is_self: true,
              is_bot_sent: false,
              delivery_status: "sent",
              sent_at: nowMs + 5_000,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/scopes/acc-1/t-1") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ found: false, scope: null }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/labels") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ labels: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/friends" || path === "/api/v1/zalo/accounts/acc-1/friends/online") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ friends: [] }) });
        return;
      }
      if (path === "/api/v1/zalo/accounts/acc-1/threads/t-1/boards") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ boards: [] }) });
        return;
      }
      if (path === "/api/v1/settings/chat") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: {
              block_seen: false,
              block_typing: false,
              block_delivered: false,
              preserve_recalled: true,
              enter_to_send: true,
              show_link_previews: true,
              updated_at: 0,
            },
          }),
        });
        return;
      }

      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({}) });
    });

    await page.goto("/inbox");
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

    // 1. SSE primary stream delivered `zalo.message` in O(1) without full refetches
    await expect(page.getByText("Pushed directly over SSE").first()).toBeVisible();
    expect(sseStreamRequests).toBeGreaterThanOrEqual(1);
    expect(fullThreadListFetchCount).toBe(1);
    expect(fullMessagesFetchCount).toBe(1);

    // 2. Switch cleanly from finite SSE mock to persistent WS failover and wait for Live status to settle
    sseFailoverMode = true;
    await expect.poll(() => activeWs, { timeout: 15_000 }).not.toBeNull();
    await expect(page.getByText("Live", { exact: true }).first()).toBeVisible();
    await page.evaluate(
      () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
    );
    await expect.poll(() => inFlightInboxFetches).toBe(0);
    const steadyBaseline = {
      fullThreads: fullThreadListFetchCount,
      deltaThreads: deltaThreadListFetchCount,
      fullMessages: fullMessagesFetchCount,
      deltaMessages: deltaMessagesFetchCount,
    };

    // 3. Virtualized ThreadRail: 220 threads loaded, far fewer mounted in DOM with aria-setsize=220
    const listItems = page.locator('[role="listitem"][aria-setsize="220"]');
    const convDrawerBtn = page.getByRole("button", { name: "Conversations" });
    const openedMobileDrawer = await convDrawerBtn.isVisible();
    if (openedMobileDrawer) {
      await convDrawerBtn.click();
    }
    await expect(listItems.first()).toBeVisible();
    const renderedRowCount = await listItems.count();
    expect(renderedRowCount).toBeGreaterThan(0);
    expect(renderedRowCount).toBeLessThan(60);

    // 4. Single shared delegated menu opens from row action button
    const actionsBtn = page.getByRole("button", { name: "Actions for Lan Client" }).first();
    await actionsBtn.click();
    await expect(page.getByRole("menuitem", { name: "Pin conversation" })).toBeVisible();
    await page.keyboard.press("Escape");

    if (openedMobileDrawer) {
      await page.keyboard.press("Escape");
      await expect(listItems.first()).toBeHidden();
    }

    // 5. Optimistic outbound send: 1st POST fails -> shows Retry/Discard; Retry reconciles via client_msg_id
    const messageViewport = page.locator('[data-slot="message-scroller-viewport"]');
    const composer = page.getByPlaceholder("Write a message…");
    await expect(composer).toBeVisible();
    await composer.fill("Optimistic hello");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(messageViewport.getByText("Optimistic hello")).toHaveCount(1);
    await expect(page.getByText("Message could not be sent")).toBeVisible();
    expect(lastClientMsgId).toMatch(/^opt-/);

    await page.getByRole("button", { name: "Retry" }).click();
    await expect(page.getByText("Message could not be sent")).toBeHidden();
    await expect(messageViewport.getByText("Optimistic hello")).toHaveCount(1);

    // 6. Steady-state O(1) push-patch over WS failover
    activeWs!.send(
      JSON.stringify({
        seq: 12,
        type: "zalo.message",
        account_id: "acc-1",
        timestamp: nowMs + 8_000,
        payload: {
          id: "m-ws-12",
          account_id: "acc-1",
          thread_id: "t-1",
          zalo_msg_id: "zm-ws-12",
          sender_uid: "u-lan",
          sender_name: "Lan Client",
          msg_type: "text",
          content_text: "Delivered over WS failover",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: nowMs + 8_000,
        },
      }),
    );
    await expect(page.getByText("Delivered over WS failover").first()).toBeVisible();

    // 7. Verify zero full thread/message list refetches and zero updated_after/after_sent_at catch-up polls in steady state
    expect(fullThreadListFetchCount).toBe(steadyBaseline.fullThreads);
    expect(deltaThreadListFetchCount).toBe(steadyBaseline.deltaThreads);
    expect(fullMessagesFetchCount).toBe(steadyBaseline.fullMessages);
    expect(deltaMessagesFetchCount).toBe(steadyBaseline.deltaMessages);

    // Verify zero EventSource MIME errors & zero page errors
    expect(consoleErrors.filter((e) => e.includes("EventSource"))).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("incoming friend requests render Accept and Decline in EN and VI without Add friend, update state on Accept/Reject, and handle failures", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    const nowSec = Math.floor(Date.now() / 1000);
    let currentLocale: "en" | "vi" = "en";
    let failNextAccept = true;
    const capturedCalls: string[] = [];

    let requestsState = [
      {
        account_id: "acc-1",
        user_id: "u-req-1",
        direction: "received",
        type: 2,
        display_name: "Minh Incoming",
        avatar_url: "",
        message: "Xin chao, ket ban nhe",
        source: 30,
        is_seen: false,
        created_at: nowSec - 120,
      },
      {
        account_id: "acc-1",
        user_id: "u-req-2",
        direction: "recommendation",
        type: 2,
        display_name: "Hoa Incoming",
        avatar_url: "",
        message: "Minh cung nhom du an",
        source: 30,
        is_seen: false,
        created_at: nowSec - 60,
      },
      {
        account_id: "acc-1",
        user_id: "u-sent-1",
        direction: "sent",
        type: 0,
        display_name: "Tuan Sent",
        avatar_url: "",
        message: "",
        source: 0,
        is_seen: false,
        created_at: nowSec - 300,
      },
      {
        account_id: "acc-1",
        user_id: "u-rec-1",
        direction: "recommendation",
        type: 1,
        display_name: "An Suggested",
        avatar_url: "",
        message: "Goi y tu danh ba",
        source: 1,
        is_seen: false,
        created_at: 0,
      },
    ];

    const friendsState = [
      {
        user_id: "u-lan",
        zalo_name: "Lan Nguyen",
        display_name: "Lan Client",
        alias: "",
        username: "lanclient",
        phone_number: "0901234567",
        avatar_url: "",
        cover_url: "",
        gender: 2,
        dob: "",
        bio_status: "Available",
        is_friend: true,
        is_close_friend: false,
        is_blocked: false,
        is_feed_blocked: false,
        is_online: true,
        last_online_at: nowSec,
        global_id: "",
      },
    ];

    await page.route("http://127.0.0.1:4173/**", async (route) => {
      if (route.request().resourceType() === "document") {
        const response = await route.fetch();
        await route.fulfill({
          response,
          headers: {
            ...response.headers(),
            "content-security-policy": STRICT_CSP,
            "permissions-policy": "camera=(), geolocation=(), microphone=()",
          },
        });
        return;
      }
      await route.continue();
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage((msg) => {
        if (typeof msg === "string" && msg.includes('"ping"')) {
          ws.send('{"type":"pong"}');
        }
      });
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: 'event: ready\ndata: {"epoch":"e-req-1","latest_seq":0}\n\n',
        });
        return;
      }

      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "",
            admin: {
              username: "admin",
              display_name: "Owner",
              preferred_locale: currentLocale,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/auth/locale" && req.method() === "PATCH") {
        const body = req.postDataJSON() as { preferred_locale?: "en" | "vi" };
        if (body.preferred_locale === "en" || body.preferred_locale === "vi") {
          currentLocale = body.preferred_locale;
        }
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            accounts: [
              {
                id: "acc-1",
                zalo_uid: "1001",
                label: "Work Zalo",
                color_tag: "blue",
                display_name: "Minh Nguyen",
                avatar_url: "",
                has_proxy: false,
                has_session: true,
                status: "connected",
                last_error: "",
                enabled: true,
                last_connected_at: nowSec - 60,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/approvals") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ approvals: [] }),
        });
        return;
      }

      if (
        path === "/api/v1/zalo/accounts/acc-1/friends" ||
        path === "/api/v1/zalo/accounts/acc-1/friends/online"
      ) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ friends: friendsState }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/close") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ friends: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/requests" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ requests: requestsState }),
        });
        return;
      }

      if (
        path === "/api/v1/zalo/accounts/acc-1/friends/requests/u-req-1/accept" &&
        req.method() === "POST"
      ) {
        capturedCalls.push("accept:u-req-1");
        if (failNextAccept) {
          failNextAccept = false;
          await route.fulfill({
            status: 500,
            contentType: "application/json",
            body: JSON.stringify({
              error: { code: "accept_friend_failed", message: "Upstream Zalo error" },
            }),
          });
          return;
        }
        requestsState = requestsState.filter((r) => r.user_id !== "u-req-1");
        friendsState.push({
          user_id: "u-req-1",
          zalo_name: "Minh Incoming",
          display_name: "Minh Incoming",
          alias: "",
          username: "",
          phone_number: "",
          avatar_url: "",
          cover_url: "",
          gender: 1,
          dob: "",
          bio_status: "",
          is_friend: true,
          is_close_friend: false,
          is_blocked: false,
          is_feed_blocked: false,
          is_online: false,
          last_online_at: nowSec,
          global_id: "",
        });
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }

      if (
        path === "/api/v1/zalo/accounts/acc-1/friends/requests/u-req-2/reject" &&
        req.method() === "POST"
      ) {
        capturedCalls.push("reject:u-req-2");
        requestsState = requestsState.filter((r) => r.user_id !== "u-req-2");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ groups: [] }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/groups/invites") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ invites: [] }),
        });
        return;
      }

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    await page.goto("/contacts");
    await expect(page.getByRole("heading", { name: "Contacts & Groups" })).toBeVisible();
    await page.getByRole("tab", { name: /Requests/i }).click();

    const receivedSection = page.locator('section[aria-labelledby="requests-received-heading"]');
    await expect(receivedSection).toBeVisible();
    await expect(receivedSection.getByText("Minh Incoming")).toBeVisible();
    await expect(receivedSection.getByText("Hoa Incoming")).toBeVisible();
    await expect(receivedSection.getByText("Xin chao, ket ban nhe")).toBeVisible();

    // EN labels: Accept + Decline on incoming cards, zero Add friend button in Incoming requests
    await expect(
      receivedSection.getByRole("button", { name: "Accept — Minh Incoming" }),
    ).toBeVisible();
    await expect(
      receivedSection.getByRole("button", { name: "Decline — Minh Incoming" }),
    ).toBeVisible();
    await expect(
      receivedSection.getByRole("button", { name: "Accept — Hoa Incoming" }),
    ).toBeVisible();
    await expect(
      receivedSection.getByRole("button", { name: "Decline — Hoa Incoming" }),
    ).toBeVisible();
    await expect(receivedSection.getByRole("button", { name: /Add friend/i })).toHaveCount(0);

    // Suggestions section renders Add friend separately
    const recommendationsSection = page.locator(
      'section[aria-labelledby="requests-recommendations-heading"]',
    );
    await expect(
      recommendationsSection.getByRole("button", { name: "Add friend" }),
    ).toBeVisible();

    // Failure path: 1st Accept fails with 500 -> shows error toast and keeps card visible
    await receivedSection.getByRole("button", { name: "Accept — Minh Incoming" }).click();
    await expect(page.getByText("Upstream Zalo error")).toBeVisible();
    await expect(receivedSection.getByText("Minh Incoming")).toBeVisible();
    expect(consoleErrors).toEqual([
      "Failed to load resource: the server responded with a status of 500 (Internal Server Error)",
    ]);
    consoleErrors.length = 0;

    // Retry Accept -> succeeds, removes Minh Incoming card cleanly
    await receivedSection.getByRole("button", { name: "Accept — Minh Incoming" }).click();
    await expect(page.getByText("Friend request accepted.")).toBeVisible();
    await expect(receivedSection.getByText("Minh Incoming")).toBeHidden();

    // WCAG 2.2 AA Axe scan in EN
    const requestsEnAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(requestsEnAxe.violations).toEqual([]);

    // Switch to Vietnamese and verify localized labels ("Đồng ý", "Từ chối") without "Kết bạn"
    await page.getByRole("button", { name: /Switch language: Tiếng Việt/i }).click();
    await expect(page.getByRole("heading", { name: "Lời mời đã nhận" })).toBeVisible();
    await expect(
      receivedSection.getByRole("button", { name: "Đồng ý — Hoa Incoming" }),
    ).toBeVisible();
    await expect(
      receivedSection.getByRole("button", { name: "Từ chối — Hoa Incoming" }),
    ).toBeVisible();
    await expect(receivedSection.getByRole("button", { name: /Kết bạn/i })).toHaveCount(0);

    // Click Từ chối (Decline/Reject) in VI -> removes Hoa Incoming card and shows VI toast
    await receivedSection.getByRole("button", { name: "Từ chối — Hoa Incoming" }).click();
    await expect(page.getByText("Đã từ chối lời mời kết bạn.")).toBeVisible();
    await expect(receivedSection).toBeHidden();

    expect(capturedCalls).toEqual(["accept:u-req-1", "accept:u-req-1", "reject:u-req-2"]);

    // WCAG 2.2 AA Axe scan in VI
    const requestsViAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(requestsViAxe.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });
});
