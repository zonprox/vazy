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

test.describe("Vazy M4 Features (Rich Inbox, Reconnect, Proxy Test, Group Controls, Tasks)", () => {
  test("renders rich attachments, group_event Marker, session_expired QR banner, recalled drawer, proxy test, and Zalo To-Do sync", async ({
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

    const capturedActions: string[] = [];

    const accountsState = [
      {
        id: "acc-1",
        zalo_uid: "1001",
        label: "Work Zalo",
        color_tag: "blue",
        display_name: "Minh Nguyen",
        avatar_url: "",
        has_proxy: true,
        has_session: true,
        auto_recover_kick: false,
        ws_last_alive_ms: Date.now() - 5000,
        status: "session_expired",
        last_error: "",
        enabled: true,
        last_connected_at: Math.floor(Date.now() / 1000) - 300,
      },
    ];

    const threadsState = [
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "g-2",
        thread_type: "group",
        display_name: "Product Squad",
        avatar_url: "",
        mode: "copilot",
        takeover_until: 0,
        last_message: "Shared location",
        last_sent_at: Date.now() - 30_000,
        unread_count: 0,
        pending_approvals: 0,
        labels: [],
      },
    ];

    const messagesState = [
      {
        id: "m-evt-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-evt-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "group_event",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 120_000,
        attachments: [
          {
            kind: "group_event",
            payload: {
              sub_type: "join",
              actor_uid: "2002",
              actor_name: "Lan",
              target_uids: ["2003"],
              target_names: ["Hoa"],
            },
          },
        ],
      },
      {
        id: "m-card-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-card-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "card",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 110_000,
        attachments: [
          {
            kind: "card",
            title: "Tuan Partner",
            payload: {
              user_id: "3009",
              display_name: "Tuan Partner",
              phone_number: "0909123456",
            },
          },
        ],
      },
      {
        id: "m-bank-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-bank-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "bank_card",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 100_000,
        attachments: [
          {
            kind: "bank_card",
            payload: {
              bank_bin: "970436",
              bank_number: "0123456789",
              holder_name: "NGUYEN VAN A",
              amount: "250000",
            },
          },
        ],
      },
      {
        id: "m-loc-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-loc-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "location",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 90_000,
        attachments: [
          {
            kind: "location",
            url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=loc",
            title: "District 1 Office",
            payload: {
              address: "123 Le Loi, District 1",
              latitude: 10.7769,
              longitude: 106.7009,
            },
          },
        ],
      },
      {
        id: "m-unsup-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-unsup-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "unsupported",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 80_000,
        attachments: [{ kind: "unsupported" }],
      },
      {
        id: "m-exp-1",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-exp-1",
        sender_uid: "2002",
        sender_name: "Lan",
        msg_type: "photo",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: Date.now() - 70_000,
        attachments: [
          {
            kind: "image",
            file_name: "old-receipt.jpg",
            archive_status: "expired",
          },
        ],
      },
    ];

    const tasksState = [
      {
        id: "task-1",
        account_id: "acc-1",
        account_label: "Work Zalo",
        title: "Review contract",
        description: "",
        status: "new",
        progress_pct: 0,
        priority: "high",
        requester_uid: "",
        assignee_uid: "",
        source_thread_id: "g-2",
        visibility: "private",
        zalo_reminder_id: "",
        zalo_todo_id: "z-todo-1",
        due_at: 0,
        updated_at: Math.floor(Date.now() / 1000) - 60,
      },
    ];

    await page.route("**/*", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const p = url.pathname;

      if (!p.startsWith("/api/") && p !== "/healthz") {
        const res = await route.fetch();
        const headers = { ...res.headers(), "content-security-policy": STRICT_CSP };
        await route.fulfill({ response: res, headers });
        return;
      }

      if (p === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            turnstile_site_key: "",
            allow_mic_recording: false,
            admin: { username: "admin", display_name: "Admin", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (p === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream",
          body: "event: ping\ndata: {}\n\n",
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ accounts: accountsState }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/qr" && req.method() === "POST") {
        capturedActions.push("start_qr");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            account_id: "acc-1",
            session_id: "qr-sess-1",
            qr_png_data:
              "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
            status: "waiting_scan",
            expires_at: Math.floor(Date.now() / 1000) + 120,
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/proxy/test" && req.method() === "POST") {
        capturedActions.push("test_proxy");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true, latency_ms: 37 }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ threads: threadsState, has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-1/g-2/messages") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ messages: messagesState, has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/inbox/recalled") {
        capturedActions.push("list_recalled");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-rec-1",
                account_id: "acc-1",
                thread_id: "g-2",
                zalo_msg_id: "m-rec-1",
                sender_uid: "2002",
                sender_name: "Lan",
                msg_type: "text",
                content_text: "Secret recalled quote",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                is_recalled: true,
                recalled_at: Date.now() - 40_000,
                sent_at: Date.now() - 45_000,
              },
            ],
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/friends/requests" && req.method() === "POST") {
        capturedActions.push("send_friend_request");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/groups/g-2") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            group: {
              account_id: "acc-1",
              group_id: "g-2",
              name: "Product Squad",
              description: "",
              group_type: 1,
              avatar_url: "",
              creator_uid: "1001",
              admin_uids: ["1001"],
              settings: {
                block_name: false,
                sign_admin_msg: false,
                add_member_only: false,
                set_topic_only: false,
                enable_msg_history: false,
                join_appr: false,
                lock_create_post: false,
                lock_create_poll: false,
                lock_send_msg: false,
                lock_view_member: true,
              },
              invite_link: "",
              invite_link_enabled: false,
              total_members: 2,
              max_members: 1000,
              global_id: "",
              members: [],
            },
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/groups/g-2/leave" && req.method() === "POST") {
        const body = req.postDataJSON() as { silent?: boolean };
        capturedActions.push(`leave_group:${Boolean(body?.silent)}`);
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (p === "/api/v1/tasks" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ tasks: tasksState }),
        });
        return;
      }

      if (p === "/api/v1/tasks" && req.method() === "POST") {
        capturedActions.push("create_task_sync");
        await route.fulfill({
          status: 201,
          contentType: "application/json",
          body: JSON.stringify({
            task: { ...tasksState[0], id: "task-2", title: "Synced task", zalo_todo_id: "" },
            zalo_sync_fallback: true,
          }),
        });
        return;
      }

      if (p === "/api/v1/settings/chat") {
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

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    await page.goto("/inbox");
    await expect(page.getByRole("heading", { name: "Product Squad" })).toBeVisible();

    // Verify Inbox rich attachments + group_event Marker + expired media + session_expired banner
    await expect(page.getByText("Work Zalo session expired")).toBeVisible();
    await expect(page.getByText("Lan added Hoa to the group")).toBeVisible();
    await expect(page.getByText("Tuan Partner")).toBeVisible();
    await expect(page.getByText("Vietcombank")).toBeVisible();
    await expect(page.getByText("250,000 VND")).toBeVisible();
    await expect(page.getByText("District 1 Office")).toBeVisible();
    await expect(page.getByText("10.77690, 106.70090")).toBeVisible();
    await expect(page.getByRole("button", { name: "Open in Maps" })).toHaveAttribute(
      "href",
      "https://maps.google.com/?q=10.7769,106.7009",
    );
    await expect(
      page.getByText("This message type is only supported inside the Zalo app."),
    ).toBeVisible();
    await expect(page.getByText("Media expired on Zalo")).toBeVisible();

    // Add friend from contact card
    await page.getByRole("button", { name: "Add friend" }).click();
    await expect(page.getByText("Friend request sent.")).toBeVisible();

    // Open Recalled messages drawer (on mobile, return to thread rail first if needed)
    const recalledBtn = page.getByRole("button", { name: "Recalled" });
    if (!(await recalledBtn.isVisible())) {
      await page.getByRole("button", { name: /Back|Conversations/i }).first().click();
    }
    await recalledBtn.click();
    await expect(page.getByText("Secret recalled quote")).toBeVisible();
    await page.getByRole("button", { name: "Open chat" }).click();

    // Exercise Leave Group with Leave silently switch toggled
    await page.getByRole("button", { name: "Toggle details panel" }).click();
    await page.getByRole("button", { name: "Leave group" }).click();
    await page.getByRole("switch", { name: "Leave silently" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Leave group" }).click();
    await expect.poll(() => capturedActions.includes("leave_group:true")).toBe(true);

    // Open Connections and test Edit Account dialog (auto_recover_kick + Test proxy)
    await page.goto("/connections");
    await expect(page.getByText("Session expired")).toBeVisible();
    const rowActionsBtn = page.getByRole("button", { name: "Actions for Work Zalo" }).first();
    if (await rowActionsBtn.isVisible()) {
      await rowActionsBtn.click();
      await page.getByRole("menuitem", { name: "Edit account" }).click();
    } else {
      await page.getByRole("button", { name: "Edit" }).first().click();
    }
    await expect(
      page.getByRole("switch", { name: "Auto-recover if signed out briefly" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Test proxy" }).click();
    await expect(page.getByText("Reachable (37 ms)")).toBeVisible();
    await page.getByRole("button", { name: "Cancel" }).click();

    // Open Tasks and verify Zalo To-Do badge + Sync toggle
    await page.goto("/tasks");
    await expect(page.getByText("Zalo To-Do").first()).toBeVisible();
    await page.getByRole("button", { name: "New task" }).click();
    await page.getByLabel("Title").fill("Synced task");
    await page.getByRole("switch", { name: "Sync with Zalo To-Do" }).click();
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Saved locally because Zalo To-Do is unavailable on this account."),
    ).toBeVisible();

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(capturedActions).toEqual(
      expect.arrayContaining([
        "send_friend_request",
        "list_recalled",
        "leave_group:true",
        "test_proxy",
        "create_task_sync",
      ]),
    );
    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("covers multi-account strip, non-sticky pinned bar, auto-scroll history, empty-thread auto-cloud, CircleOffIcon, Kbd removal, quote resolution, and GroupsTab silent leave", async ({
    page,
  }, testInfo) => {
    test.setTimeout(150_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    const historyCalls: string[] = [];
    const leaveCalls: Array<{ groupId: string; silent: boolean }> = [];
    const now = Date.now();

    const accountsState = [
      {
        id: "acc-1",
        zalo_uid: "1001",
        label: "Work Zalo",
        color_tag: "blue",
        display_name: "Minh Work",
        avatar_url: "",
        has_proxy: false,
        has_session: true,
        auto_recover_kick: false,
        ws_last_alive_ms: now - 2000,
        status: "connected",
        last_error: "",
        enabled: true,
        last_connected_at: Math.floor(now / 1000) - 60,
      },
      {
        id: "acc-2",
        zalo_uid: "1002",
        label: "Personal Zalo",
        color_tag: "teal",
        display_name: "Minh Personal",
        avatar_url: "",
        has_proxy: false,
        has_session: true,
        auto_recover_kick: false,
        ws_last_alive_ms: now - 2000,
        status: "connected",
        last_error: "",
        enabled: true,
        last_connected_at: Math.floor(now / 1000) - 120,
      },
    ];

    const threadsState = [
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "g-2",
        thread_type: "group",
        display_name: "Product Squad",
        avatar_url: "",
        mode: "copilot",
        takeover_until: 0,
        last_message: "Pinned update",
        last_sent_at: now - 10_000,
        unread_count: 2,
        pending_approvals: 0,
        labels: [],
      },
      {
        account_id: "acc-2",
        account_label: "Personal Zalo",
        thread_id: "t-short",
        thread_type: "user",
        display_name: "Short Thread Friend",
        avatar_url: "",
        mode: "observe",
        takeover_until: 0,
        last_message: "Latest short message",
        last_sent_at: now - 40_000,
        unread_count: 0,
        pending_approvals: 0,
        labels: [],
      },
      {
        account_id: "acc-2",
        account_label: "Personal Zalo",
        thread_id: "t-empty",
        thread_type: "user",
        display_name: "Cloud Only Friend",
        avatar_url: "",
        mode: "observe",
        takeover_until: 0,
        last_message: "Older cloud ping",
        last_sent_at: now - 50_000,
        unread_count: 1,
        pending_approvals: 0,
        labels: [],
      },
    ];

    const page1Messages = Array.from({ length: 24 }, (_, idx) => {
      const n = idx + 1;
      const sentAt = now - (30 - n) * 60_000;
      if (n === 22) {
        return {
          id: "m-quote-blank",
          account_id: "acc-1",
          thread_id: "g-2",
          zalo_msg_id: "m-quote-blank",
          sender_uid: "9001",
          sender_name: "Minh Member",
          msg_type: "text",
          content_text: "Blank quote author check",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: sentAt,
          reply_quote: {
            msg_id: "m-1",
            sender_uid: "   ",
            sender_name: "Owner",
            text: "Quoted message without author",
          },
        };
      }
      if (n === 23) {
        return {
          id: "m-quote-self",
          account_id: "acc-1",
          thread_id: "g-2",
          zalo_msg_id: "m-quote-self",
          sender_uid: "9001",
          sender_name: "Minh Member",
          msg_type: "text",
          content_text: "Confirmed your note",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: sentAt,
          reply_quote: {
            msg_id: "m-1",
            sender_uid: "1001",
            sender_name: "",
            is_self: true,
            text: "Original self text",
          },
        };
      }
      if (n === 24) {
        return {
          id: "m-quote-member",
          account_id: "acc-1",
          thread_id: "g-2",
          zalo_msg_id: "m-quote-member",
          sender_uid: "1001",
          sender_name: "Minh Work",
          msg_type: "text",
          content_text: "Got it, thanks",
          media_extract: "",
          is_self: true,
          is_bot_sent: false,
          sent_at: sentAt,
          reply_quote: {
            msg_id: "m-2",
            sender_uid: "9001",
            sender_name: "Owner",
            text: "Non-friend member note",
          },
        };
      }
      return {
        id: `m-${n}`,
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: `m-${n}`,
        sender_uid: "9001",
        sender_name: "Minh Member",
        msg_type: "text",
        content_text: `Message number ${n} in history`,
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: sentAt,
      };
    });

    const localOlderMessages = [
      {
        id: "m-local-0",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-local-0",
        sender_uid: "9001",
        sender_name: "Minh Member",
        msg_type: "text",
        content_text: "Local older history entry",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: now - 40 * 60_000,
      },
    ];

    const cloudOlderMessages = [
      {
        id: "m-cloud-0",
        account_id: "acc-1",
        thread_id: "g-2",
        zalo_msg_id: "m-cloud-0",
        sender_uid: "9001",
        sender_name: "Minh Member",
        msg_type: "text",
        content_text: "Cloud older history entry",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: now - 60 * 60_000,
      },
    ];

    await page.route("**/*", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const p = url.pathname;

      if (!p.startsWith("/api/") && p !== "/healthz") {
        const res = await route.fetch();
        const headers = { ...res.headers(), "content-security-policy": STRICT_CSP };
        await route.fulfill({ response: res, headers });
        return;
      }

      if (p === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            turnstile_site_key: "",
            allow_mic_recording: false,
            admin: { username: "admin", display_name: "Admin", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (p === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream",
          body: "event: ping\ndata: {}\n\n",
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ accounts: accountsState }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads") {
        const accFilter = url.searchParams.get("account_id");
        const filtered = accFilter
          ? threadsState.filter((th) => th.account_id === accFilter)
          : threadsState;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ threads: filtered, has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-1/g-2/messages" && req.method() === "GET") {
        const beforeSentAt = url.searchParams.get("before_sent_at");
        if (beforeSentAt) {
          historyCalls.push(`local:${beforeSentAt}`);
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({ messages: localOlderMessages, has_more: false }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ messages: page1Messages, has_more: true }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/threads/g-2/history/older" && req.method() === "POST") {
        historyCalls.push("ws_older");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ messages: [], has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/threads/g-2/history/cloud" && req.method() === "POST") {
        historyCalls.push("cloud:g-2");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ messages: cloudOlderMessages, has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-2/t-short/messages" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-short-1",
                account_id: "acc-2",
                thread_id: "t-short",
                zalo_msg_id: "m-short-1",
                sender_uid: "7777",
                sender_name: "Short Thread Friend",
                msg_type: "text",
                content_text: "Latest short message",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: now - 40_000,
              },
            ],
            has_more: false,
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-2/threads/t-short/history/older" && req.method() === "POST") {
        historyCalls.push("ws_older:t-short");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-short-0",
                account_id: "acc-2",
                thread_id: "t-short",
                zalo_msg_id: "m-short-0",
                sender_uid: "7777",
                sender_name: "Short Thread Friend",
                msg_type: "text",
                content_text: "Auto-loaded short thread older message",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: now - 90_000,
              },
            ],
            has_more: false,
          }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-2/t-empty/messages" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ messages: [], has_more: false }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-2/threads/t-empty/history/cloud" && req.method() === "POST") {
        historyCalls.push("cloud:t-empty");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-empty-cloud-1",
                account_id: "acc-2",
                thread_id: "t-empty",
                zalo_msg_id: "m-empty-cloud-1",
                sender_uid: "8888",
                sender_name: "Cloud Only Friend",
                msg_type: "text",
                content_text: "Fetched automatically from cloud",
                media_extract: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: now - 45_000,
              },
            ],
            has_more: false,
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/threads/g-2/boards") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            boards: [
              {
                id: "board-pin-1",
                board_type: "pinned_msg",
                title: "Pinned team kickoff",
                is_pinned: true,
                created_at: now - 60_000,
                payload: { msg_id: "m-20" },
              },
            ],
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/groups/g-2" || p === "/api/v1/zalo/accounts/acc-1/groups") {
        const groupObj = {
          account_id: "acc-1",
          group_id: "g-2",
          name: "Product Squad",
          description: "Weekly roadmap",
          group_type: 1,
          avatar_url: "",
          creator_uid: "1001",
          admin_uids: ["1001"],
          settings: {
            block_name: false,
            sign_admin_msg: false,
            add_member_only: false,
            set_topic_only: false,
            enable_msg_history: false,
            join_appr: false,
            lock_create_post: false,
            lock_create_poll: false,
            lock_send_msg: false,
            lock_view_member: false,
          },
          invite_link: "",
          invite_link_enabled: false,
          total_members: 2,
          max_members: 1000,
          global_id: "",
          members: [
            { user_id: "1001", display_name: "Minh Work", role: "owner", avatar_url: "" },
            { user_id: "9001", display_name: "Minh Member", role: "member", avatar_url: "" },
          ],
        };
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(
            p.endsWith("/groups") ? { groups: [groupObj] } : { group: groupObj },
          ),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/groups/g-2/leave" && req.method() === "POST") {
        const body = req.postDataJSON() as { silent?: boolean };
        leaveCalls.push({ groupId: "g-2", silent: Boolean(body?.silent) });
        await route.fulfill({ status: 204, body: "" });
        return;
      }

      if (p === "/api/v1/settings/chat") {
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

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    await page.goto("/inbox");
    await expect(page.getByRole("heading", { name: "Product Squad" })).toBeVisible();

    // Item 5: Zero <Kbd> shortcut badges next to send button
    await expect(
      page.getByRole("button", { name: "Send" }).locator("..").locator("kbd"),
    ).toHaveCount(0);

    // Item 6: Sending-as cue in composer + inline account indicator in header
    await expect(page.getByText("Sending as Work Zalo")).toBeVisible();
    await expect(page.getByRole("button", { name: "Work Zalo", exact: true })).toBeVisible();

    // Item 2: Quote author resolution ("You" for is_self + member fallback filtering "Owner" + blank sender_uid fallback)
    await expect(page.getByText("Replying to You")).toBeVisible();
    await expect(page.getByText("Replying to Minh Member")).toBeVisible();
    await expect(page.getByText("Replying to Owner")).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Reply Quoted message without author" }),
    ).toBeVisible();

    // Item 4: Icon-only remove-reaction button with CircleOffIcon + tooltip
    const reactBtn = page.getByRole("button", { name: "React" }).last();
    await reactBtn.click();
    const removeRxBtn = page.getByRole("button", { name: "Remove reaction" });
    await expect(removeRxBtn).toBeVisible();
    await expect(removeRxBtn).toHaveText("");
    if (testInfo.project.name === "desktop-chromium") {
      await removeRxBtn.hover();
      await expect(
        page.locator('[data-slot="tooltip-content"]', { hasText: "Remove reaction" }),
      ).toBeVisible();
    }
    await page.keyboard.press("Escape");

    // Item 7 Option A: Non-sticky pinned bar inside MessageScrollerViewport + Header PinIcon shortcut
    const viewport = page.locator('[data-slot="message-scroller-viewport"]');
    await expect(viewport.getByText("Pinned team kickoff")).toBeVisible();
    const pinnedPosition = await viewport
      .getByText("Pinned team kickoff")
      .evaluate((el) => {
        let cur: HTMLElement | null = el as HTMLElement;
        while (cur && cur.dataset.slot !== "message-scroller-viewport") {
          const pos = window.getComputedStyle(cur).position;
          if (pos === "sticky" || pos === "fixed") return pos;
          cur = cur.parentElement;
        }
        return "static";
      });
    expect(pinnedPosition).toBe("static");

    await page.getByRole("button", { name: "Pinned messages (1)" }).click();
    await expect(page.getByRole("tab", { name: "Pinned" })).toHaveAttribute("aria-selected", "true");
    // Close drawer if mobile sheet or desktop drawer is open before testing scroll
    const closeDetailsBtn = page.getByRole("button", { name: "Toggle details panel" });
    if (await closeDetailsBtn.isVisible()) {
      await closeDetailsBtn.click();
    } else {
      await page.keyboard.press("Escape");
    }

    // Item 3: No manual history buttons; no pre-scroll fetch; auto-scroll to top chains local -> WS -> cloud -> Beginning
    await expect(page.getByRole("button", { name: /Load older|Load from cloud|Load more/i })).toHaveCount(0);
    await page.waitForTimeout(250);
    expect(historyCalls).toEqual([]);

    await viewport.evaluate((el) => {
      el.scrollTop = 0;
    });
    await expect(page.getByText("Local older history entry")).toBeVisible();
    await expect(page.getByText("Cloud older history entry")).toBeVisible();
    await expect(page.getByText("Beginning of conversation")).toBeVisible();
    expect(historyCalls).toEqual(
      expect.arrayContaining([expect.stringMatching(/^local:/), "ws_older", "cloud:g-2"]),
    );

    // Item 6: ThreadRail multi-account filter strip + AccountCornerAvatar + Tier-1 toggle
    const conversationsBtn = page.getByRole("button", { name: /Conversations/i });
    if (await conversationsBtn.isVisible()) {
      await conversationsBtn.click();
    }
    const filterGroup = page.getByRole("group", { name: "Filter by account" });
    await expect(filterGroup).toBeVisible();
    await expect(filterGroup.getByRole("button", { name: "All" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(
      page.locator('[data-slot="item-media"] [data-slot="avatar"] .sr-only', {
        hasText: "Work Zalo",
      }),
    ).toBeVisible();

    // Filter to Work Zalo -> Tier 1 hides AccountCornerAvatar and header AccountInlineIndicator
    await filterGroup.getByRole("button", { name: /Work Zalo/ }).click();
    await expect(
      page.locator('[data-slot="item-media"] [data-slot="avatar"] .sr-only', {
        hasText: "Work Zalo",
      }),
    ).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Work Zalo", exact: true })).toHaveCount(0);
    await expect(page.getByText("Sending as Work Zalo")).toBeVisible();

    // Reset to All -> open short non-scrollable thread to verify auto-load without wheel/scroll, then open empty thread
    await filterGroup.getByRole("button", { name: "All" }).click();
    await page.getByText("Short Thread Friend").click();
    await expect(page.getByText("Auto-loaded short thread older message")).toBeVisible();
    expect(historyCalls).toContain("ws_older:t-short");

    if (await conversationsBtn.isVisible()) {
      await conversationsBtn.click();
    }
    await page.getByText("Cloud Only Friend").click();
    await expect(page.getByText("Fetched automatically from cloud")).toBeVisible();
    expect(historyCalls).toContain("cloud:t-empty");

    // Item 8: GroupsTab CardAction Leave & Silent Leave + creator notice
    await page.goto("/contacts");
    await page.getByRole("tab", { name: "Groups" }).click();
    await page.getByRole("button", { name: "Actions for Product Squad" }).click();
    await expect(page.getByRole("menuitem", { name: "Leave group" })).toBeVisible();
    await page.getByRole("menuitem", { name: "Leave silently" }).click();
    const alertDialog = page.getByRole("alertdialog");
    await expect(alertDialog.getByText("Leave Product Squad silently?")).toBeVisible();
    await expect(
      alertDialog.getByText("You are the group owner. Transfer ownership before leaving if needed."),
    ).toBeVisible();
    await expect(alertDialog.getByRole("switch", { name: "Leave silently" })).toBeChecked();
    await alertDialog.getByRole("button", { name: "Leave silently" }).click();
    await expect.poll(() => leaveCalls.some((c) => c.groupId === "g-2" && c.silent)).toBe(true);

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("renders Zalo original 'My Documents' name and scrolls My Documents + pinned chats away naturally when scrolling down", async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => pageErrors.push(String(err)));

    const now = Date.now();
    const accountsState = [
      {
        id: "acc-1",
        zalo_uid: "1001",
        label: "Work Zalo",
        color_tag: "blue",
        display_name: "Minh Work",
        avatar_url: "",
        has_proxy: false,
        has_session: true,
        status: "connected",
        last_error: "",
        enabled: true,
        last_connected_at: Math.floor(now / 1000) - 60,
      },
    ];

    const threadsState = [
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "cloud-1001",
        thread_type: "user",
        display_name: "My Cloud", // Legacy custom name must normalize to Zalo's original "My Documents"
        avatar_url: "",
        mode: "ignore",
        takeover_until: 0,
        last_message: "Saved notes",
        last_sent_at: now - 500_000,
        unread_count: 0,
        pending_approvals: 0,
        is_my_cloud: true,
        is_pinned: true,
        pin_order: 0,
        labels: [],
      },
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "pin-1",
        thread_type: "user",
        display_name: "Pinned Boss",
        avatar_url: "",
        mode: "copilot",
        takeover_until: 0,
        last_message: "Quarterly plan",
        last_sent_at: now - 400_000,
        unread_count: 0,
        pending_approvals: 0,
        is_my_cloud: false,
        is_pinned: true,
        pin_order: 1,
        labels: [],
      },
      ...Array.from({ length: 30 }, (_, i) => ({
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: `reg-${i + 1}`,
        thread_type: "user",
        display_name: `Regular Contact ${i + 1}`,
        avatar_url: "",
        mode: "observe",
        takeover_until: 0,
        last_message: `Hello #${i + 1}`,
        last_sent_at: now - (i + 1) * 1000,
        unread_count: 0,
        pending_approvals: 0,
        is_my_cloud: false,
        is_pinned: false,
        pin_order: 0,
        labels: [],
      })),
    ];

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    await page.route("**/api/v1/**", async (route) => {
      const url = new URL(route.request().url());
      const p = url.pathname;
      if (p === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            turnstile_site_key: "",
            allow_mic_recording: false,
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }
      if (p === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: 'event: ready\ndata: {"epoch":"e-cloud","latest_seq":1}\n\n',
        });
        return;
      }
      if (p === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ accounts: accountsState }),
        });
        return;
      }
      if (p === "/api/v1/inbox/threads") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ threads: threadsState, has_more: false }),
        });
        return;
      }
      if (p.endsWith("/messages")) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-1",
                account_id: "acc-1",
                thread_id: "cloud-1001",
                zalo_msg_id: "zm-1",
                sender_uid: "1001",
                sender_name: "Minh Work",
                msg_type: "text",
                content_text: "Saved notes",
                media_extract: "",
                is_self: true,
                is_bot_sent: false,
                sent_at: now - 500_000,
                attachments: [],
              },
            ],
            has_more: false,
            has_more_older: false,
            has_more_newer: false,
          }),
        });
        return;
      }
      if (p === "/api/v1/settings/chat") {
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
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    await page.goto("/inbox");

    if ((page.viewportSize()?.width ?? 1280) < 1024) {
      await page.getByRole("button", { name: "Conversations" }).click();
    }

    const threadList = page.getByRole("list", { name: "Conversation list" });
    await expect(threadList).toBeVisible();

    // 1. Original Zalo name "My Documents" is shown (never custom "My Cloud" / "Cloud của tôi")
    await expect(page.getByText("My Cloud", { exact: true })).toHaveCount(0);
    await expect(page.getByText("Cloud của tôi", { exact: true })).toHaveCount(0);
    await expect(threadList.getByText("My Documents", { exact: true })).toBeVisible();
    await expect(threadList.getByText("Pinned Boss", { exact: true })).toBeVisible();

    // Verify order at top of list: My Documents (pos 1) -> Pinned Boss (pos 2) -> Regular Contact 1 (pos 3)
    const firstRow = threadList.locator('[role="listitem"][aria-posinset="1"]');
    const secondRow = threadList.locator('[role="listitem"][aria-posinset="2"]');
    await expect(firstRow).toContainText("My Documents");
    await expect(secondRow).toContainText("Pinned Boss");

    // 2. Scroll down the thread list viewport: BOTH My Documents and Pinned Boss must scroll away (not sticky/fixed!)
    const scrollViewport = threadList.locator("xpath=ancestor::*[@data-slot='scroll-area-viewport']");
    await scrollViewport.evaluate((el) => {
      el.scrollTop = 1400;
      el.dispatchEvent(new Event("scroll"));
    });

    await expect(threadList.getByText("My Documents", { exact: true })).toHaveCount(0);
    await expect(threadList.getByText("Pinned Boss", { exact: true })).toHaveCount(0);
    await expect(threadList.getByText("Regular Contact 20", { exact: true })).toBeVisible();

    // 3. Scroll back to top: My Documents and Pinned Boss are fixed at the very top again
    await scrollViewport.evaluate((el) => {
      el.scrollTop = 0;
      el.dispatchEvent(new Event("scroll"));
    });
    await expect(threadList.getByText("My Documents", { exact: true })).toBeVisible();
    await expect(threadList.getByText("Pinned Boss", { exact: true })).toBeVisible();

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("Favicon 200, desktop left sidebar toggle, My Documents delete permissions, and multi-select batch actions", async ({
    page,
    request,
    baseURL,
  }) => {
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => pageErrors.push(String(err)));

    // 1. Both /favicon.svg and /favicon.ico return 200 with zero 404 errors.
    const svgRes = await request.get(`${baseURL}/favicon.svg`);
    expect(svgRes.status()).toBe(200);
    const icoRes = await request.get(`${baseURL}/favicon.ico`);
    expect(icoRes.status()).toBe(200);

    const now = Date.now();
    const deletePayloads: Array<{ msgId: string; body: Record<string, unknown> }> = [];
    const bulkDeletePayloads: Array<{ threadId: string; body: Record<string, unknown> }> = [];
    const bulkUndoPayloads: Array<{ threadId: string; body: Record<string, unknown> }> = [];
    const forwardPayloads: Array<Record<string, unknown>> = [];

    const accountsState = [
      {
        id: "acc-1",
        zalo_uid: "1001",
        label: "Work Zalo",
        display_name: "Minh Work",
        avatar_url: "",
        status: "connected",
        proxy_url: "",
        proxy_set: false,
      },
    ];

    const threadsState = [
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "cloud-1001",
        thread_type: "user",
        display_name: "My Documents",
        avatar_url: "",
        mode: "ignore",
        takeover_until: 0,
        last_message: "Saved doc",
        last_sent_at: now - 10_000,
        unread_count: 0,
        pending_approvals: 0,
        is_my_cloud: true,
        is_pinned: true,
        pin_order: 0,
        labels: [],
      },
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "u-alice",
        thread_type: "user",
        display_name: "Alice Nguyen",
        avatar_url: "",
        mode: "observe",
        takeover_until: 0,
        last_message: "See you tomorrow",
        last_sent_at: now - 20_000,
        unread_count: 0,
        pending_approvals: 0,
        is_my_cloud: false,
        is_pinned: false,
        pin_order: 0,
        labels: [],
      },
    ];

    const messagesByThread: Record<string, Array<Record<string, unknown>>> = {
      "cloud-1001": [
        {
          id: "cloud-m1",
          account_id: "acc-1",
          thread_id: "cloud-1001",
          zalo_msg_id: "8513950793063",
          zalo_cli_msg_id: "1735000000001",
          sender_uid: "1001",
          sender_name: "Minh Work",
          msg_type: "text",
          content_text: "My saved document link",
          media_extract: "",
          is_self: true,
          is_bot_sent: false,
          sent_at: now - 60_000,
          attachments: [],
        },
      ],
      "u-alice": [
        {
          id: "alice-m1",
          account_id: "acc-1",
          thread_id: "u-alice",
          zalo_msg_id: "zm-a1",
          zalo_cli_msg_id: "1735000000011",
          sender_uid: "1001",
          sender_name: "Minh Work",
          msg_type: "text",
          content_text: "First self message",
          media_extract: "",
          is_self: true,
          is_bot_sent: false,
          sent_at: now - 50_000,
          attachments: [],
        },
        {
          id: "alice-m2",
          account_id: "acc-1",
          thread_id: "u-alice",
          zalo_msg_id: "zm-a2",
          zalo_cli_msg_id: "1735000000012",
          sender_uid: "u-alice",
          sender_name: "Alice Nguyen",
          msg_type: "text",
          content_text: "Middle peer message",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: now - 40_000,
          attachments: [],
        },
        {
          id: "alice-m3",
          account_id: "acc-1",
          thread_id: "u-alice",
          zalo_msg_id: "zm-a3",
          zalo_cli_msg_id: "1735000000013",
          sender_uid: "1001",
          sender_name: "Minh Work",
          msg_type: "text",
          content_text: "Third self message",
          media_extract: "",
          is_self: true,
          is_bot_sent: false,
          sent_at: now - 30_000,
          attachments: [],
        },
      ],
    };

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const p = url.pathname;
      if (p === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            turnstile_site_key: "",
            allow_mic_recording: false,
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }
      if (p === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: 'event: ready\ndata: {"epoch":"e-bulk","latest_seq":1}\n\n',
        });
        return;
      }
      if (p === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ accounts: accountsState }),
        });
        return;
      }
      if (p === "/api/v1/inbox/threads") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ threads: threadsState, has_more: false }),
        });
        return;
      }
      const msgMatch = p.match(/^\/api\/v1\/inbox\/threads\/acc-1\/([^/]+)\/messages$/);
      if (msgMatch && req.method() === "GET") {
        const tid = decodeURIComponent(msgMatch[1]!);
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: messagesByThread[tid] ?? [],
            has_more: false,
            has_more_older: false,
            has_more_newer: false,
          }),
        });
        return;
      }
      const delMatch = p.match(/^\/api\/v1\/zalo\/accounts\/acc-1\/messages\/([^/]+)$/);
      if (delMatch && req.method() === "DELETE") {
        const body = req.postDataJSON() as Record<string, unknown>;
        deletePayloads.push({ msgId: decodeURIComponent(delMatch[1]!), body });
        await route.fulfill({ status: 204, body: "" });
        return;
      }
      const bulkDelMatch = p.match(
        /^\/api\/v1\/zalo\/accounts\/acc-1\/threads\/([^/]+)\/messages\/bulk-delete$/,
      );
      if (bulkDelMatch && req.method() === "POST") {
        const body = req.postDataJSON() as { msg_ids: string[]; only_me: boolean };
        bulkDeletePayloads.push({ threadId: decodeURIComponent(bulkDelMatch[1]!), body });
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true, succeeded_ids: body.msg_ids, failed: [] }),
        });
        return;
      }
      const bulkUndoMatch = p.match(
        /^\/api\/v1\/zalo\/accounts\/acc-1\/threads\/([^/]+)\/messages\/bulk-undo$/,
      );
      if (bulkUndoMatch && req.method() === "POST") {
        const body = req.postDataJSON() as { msg_ids: string[] };
        bulkUndoPayloads.push({ threadId: decodeURIComponent(bulkUndoMatch[1]!), body });
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true, succeeded_ids: body.msg_ids, failed: [] }),
        });
        return;
      }
      if (p === "/api/v1/zalo/accounts/acc-1/messages/forward" && req.method() === "POST") {
        const body = req.postDataJSON() as Record<string, unknown>;
        forwardPayloads.push(body);
        const ids = Array.isArray(body.msg_ids) ? (body.msg_ids as string[]) : [];
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            ok: true,
            succeeded_ids: ids,
            forwarded_count: ids.length,
            failed: [],
          }),
        });
        return;
      }
      if (p === "/api/v1/settings/chat") {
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
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    await page.goto("/inbox");

    const viewport = page.viewportSize();
    const isDesktop = (viewport?.width ?? 1280) >= 1024;

    if (isDesktop) {
      // 2. Desktop left sidebar toggle hides & restores conversation list cleanly.
      const threadList = page.getByRole("list", { name: "Conversation list" });
      await expect(threadList).toBeVisible();
      const sidebarToggle = page.getByRole("button", { name: "Toggle conversation list" });
      await expect(sidebarToggle).toHaveAttribute("aria-pressed", "true");
      await sidebarToggle.click();
      await expect(threadList).toBeHidden();
      await expect(sidebarToggle).toHaveAttribute("aria-pressed", "false");
      await sidebarToggle.click();
      await expect(threadList).toBeVisible();
      await expect(sidebarToggle).toHaveAttribute("aria-pressed", "true");
    } else {
      await expect(page.getByRole("heading", { name: "My Documents", level: 2 })).toBeVisible();
    }

    // 3. My Documents message menu hides Recall & Delete for everyone, and Delete sends only_me: true.
    await expect(page.getByText("My saved document link")).toBeVisible();
    const cloudMsgRow = page.locator("#msg-8513950793063");
    await cloudMsgRow.hover();
    await cloudMsgRow.getByRole("button", { name: "More" }).click();
    await expect(page.getByRole("menuitem", { name: "Recall" })).toHaveCount(0);
    await expect(page.getByRole("menuitem", { name: "Delete for everyone" })).toHaveCount(0);
    await page.getByRole("menuitem", { name: "Delete" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
    await expect.poll(() => deletePayloads.length).toBe(1);
    expect(deletePayloads[0]).toEqual({
      msgId: "8513950793063",
      body: { thread_id: "cloud-1001", only_me: true },
    });

    // 4. Switch to Alice Nguyen and test multi-select (Forward, Recall, Delete).
    if (!isDesktop) {
      await page.getByRole("button", { name: "Conversations" }).click();
    }
    await page.getByRole("list", { name: "Conversation list" }).getByText("Alice Nguyen").click();
    await expect(page.getByText("First self message")).toBeVisible();

    // Enter select mode via header toggle
    await page.getByRole("button", { name: "Select messages" }).click();
    const bulkBar = page.getByRole("region", { name: "Select messages" });
    await expect(bulkBar).toBeVisible();

    // Select 1st and 3rd messages via checkboxes
    const checkboxes = page.getByRole("checkbox", { name: "Select message" });
    await expect(checkboxes).toHaveCount(3);
    await checkboxes.nth(0).click();
    await checkboxes.nth(2).click();
    await expect(bulkBar.getByText("2 selected")).toBeVisible();

    // Multi-message forward sends msg_ids array
    await bulkBar.getByRole("button", { name: "Forward" }).click();
    const fwdDialog = page.getByRole("dialog");
    await expect(fwdDialog.getByText("Forwarding 2 selected messages")).toBeVisible();
    await fwdDialog.getByRole("checkbox", { name: "My Documents" }).click();
    await fwdDialog.getByRole("button", { name: "Forward" }).click();
    await expect.poll(() => forwardPayloads.length).toBe(1);
    expect(forwardPayloads[0]).toMatchObject({
      target_thread_ids: ["cloud-1001"],
      msg_ids: ["zm-a1", "zm-a3"],
    });

    // Re-enter select mode and test bulk Recall (only self messages eligible)
    await page.getByRole("button", { name: "Select messages" }).click();
    await page.getByRole("checkbox", { name: "Select all loaded messages" }).click();
    await expect(bulkBar.getByText("3 selected")).toBeVisible();
    await bulkBar.getByRole("button", { name: "Recall" }).click();
    const undoDialog = page.getByRole("alertdialog");
    await expect(undoDialog.getByText("Recall 2 messages?")).toBeVisible();
    await undoDialog.getByRole("button", { name: "Recall" }).click();
    await expect.poll(() => bulkUndoPayloads.length).toBe(1);
    expect(bulkUndoPayloads[0]).toEqual({
      threadId: "u-alice",
      body: { msg_ids: ["zm-a1", "zm-a3"] },
    });

    // Re-enter select mode and test bulk Delete
    await page.getByRole("button", { name: "Select messages" }).click();
    await page.getByRole("checkbox", { name: "Select all loaded messages" }).click();
    await bulkBar.getByRole("button", { name: "Delete" }).click();
    const delDialog = page.getByRole("alertdialog");
    await expect(delDialog.getByText("Delete 3 messages?")).toBeVisible();
    await delDialog.getByRole("button", { name: "Delete" }).click();
    await expect.poll(() => bulkDeletePayloads.length).toBe(1);
    expect(bulkDeletePayloads[0]).toEqual({
      threadId: "u-alice",
      body: { msg_ids: ["zm-a1", "zm-a2", "zm-a3"], only_me: true },
    });

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });
});
