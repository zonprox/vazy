import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";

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

// Minimal valid 1x1 PNG & GIF89a fixtures (offline, zero external requests)
const VALID_1X1_PNG_BYTES = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
  "base64",
);
const VALID_GIF89A_BYTES = Buffer.from(
  "R0lGODlhAQABAPAAAP///wAAACH5BAAAAAAALAAAAAABAAEAAAICRAEAOw==",
  "base64",
);

async function attachSecurityListeners(page: Page) {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];

  await page.addInitScript(() => {
    const violations: string[] = [];
    (window as unknown as { __vazyCspViolations?: string[] }).__vazyCspViolations = violations;
    document.addEventListener("securitypolicyviolation", (ev) => {
      violations.push(`${ev.violatedDirective}:${ev.blockedURI || "inline"}`);
    });
  });

  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });
  page.on("pageerror", (err) => {
    pageErrors.push(err.message);
  });

  return {
    consoleErrors,
    pageErrors,
    async collectCspViolations() {
      return page.evaluate(
        () =>
          (window as unknown as { __vazyCspViolations?: string[] }).__vazyCspViolations ?? [],
      );
    },
  };
}

async function openMobileThreadRailIfNeeded(page: Page) {
  const conversationsBtn = page.getByRole("button", { name: "Conversations" });
  if (await conversationsBtn.isVisible()) {
    const conversationsDialog = page.getByRole("dialog", { name: "Conversations" });
    if (await conversationsDialog.isVisible()) {
      await conversationsDialog.waitFor({ state: "hidden", timeout: 1_500 }).catch(() => {});
    }
    if (!(await conversationsDialog.isVisible())) {
      await conversationsBtn.click();
      await expect(conversationsDialog).toBeVisible();
    }
    await expect(page.getByPlaceholder("Search conversations")).toBeVisible();
  }
}

test.describe("Tracks A, B & C E2E Verification (Search, Detached Window, Global Nav, Custom Stickers)", () => {
  test("Track A: in-thread Vietnamese search, Ctrl/Cmd+F, detached historical window, live-tail WS/SSE guard, Back to latest, and global search deep-links", async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const listeners = await attachSecurityListeners(page);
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
        thread_id: "t-1",
        thread_type: "group",
        display_name: "Product Squad",
        avatar_url: "",
        mode: "copilot",
        takeover_until: 0,
        last_message: "Latest squad ping",
        last_sent_at: now - 5_000,
        unread_count: 0,
        pending_approvals: 0,
        labels: [],
      },
      {
        account_id: "acc-1",
        account_label: "Work Zalo",
        thread_id: "t-legal",
        thread_type: "user",
        display_name: "Legal Partner",
        avatar_url: "",
        mode: "observe",
        takeover_until: 0,
        last_message: "Ping",
        last_sent_at: now - 60_000,
        unread_count: 0,
        pending_approvals: 0,
        labels: [],
      },
    ];

    const latestMessagesT1 = [
      {
        id: "m-latest-1",
        account_id: "acc-1",
        thread_id: "t-1",
        zalo_msg_id: "m-latest-1",
        sender_uid: "2001",
        sender_name: "Lan",
        msg_type: "text",
        content_text: "Chốt lịch họp tuần này nhé",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: now - 15_000,
      },
      {
        id: "m-latest-2",
        account_id: "acc-1",
        thread_id: "t-1",
        zalo_msg_id: "m-latest-2",
        sender_uid: "1001",
        sender_name: "Minh Work",
        msg_type: "text",
        content_text: "Latest squad ping",
        media_extract: "",
        is_self: true,
        is_bot_sent: false,
        sent_at: now - 5_000,
      },
    ];

    const historicalMessagesT1 = Array.from({ length: 20 }, (_, idx) => {
      const n = idx + 1;
      const sentAt = now - (40 - n) * 60_000;
      if (n === 10) {
        return {
          id: "m-hist-2",
          account_id: "acc-1",
          thread_id: "t-1",
          zalo_msg_id: "m-hist-2",
          sender_uid: "2001",
          sender_name: "Lan",
          msg_type: "text",
          content_text: "Ký kết Hợp đồng cung cấp dịch vụ 2027",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: sentAt,
        };
      }
      if (n === 11) {
        return {
          id: "m-hist-3",
          account_id: "acc-1",
          thread_id: "t-1",
          zalo_msg_id: "m-hist-3",
          sender_uid: "1001",
          sender_name: "Minh Work",
          msg_type: "text",
          content_text: "Đã nhận bản Hợp đồng bản PDF",
          media_extract: "",
          is_self: true,
          is_bot_sent: false,
          sent_at: sentAt,
        };
      }
      return {
        id: `m-hist-pad-${n}`,
        account_id: "acc-1",
        thread_id: "t-1",
        zalo_msg_id: `m-hist-pad-${n}`,
        sender_uid: "2001",
        sender_name: "Lan",
        msg_type: "text",
        content_text: `Trao đổi lịch sử số ${n}`,
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: sentAt,
      };
    });

    const legalHistoricalMessages = [
      {
        id: "m-legal-42",
        account_id: "acc-1",
        thread_id: "t-legal",
        zalo_msg_id: "m-legal-42",
        sender_uid: "3001",
        sender_name: "Legal Partner",
        msg_type: "text",
        content_text: "Đã duyệt hợp đồng mới và gửi bản scan",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: now - 7_200_000,
      },
    ];

    const queuedLiveEvents: Array<Record<string, unknown>> = [];
    const messageWindowRequests: string[] = [];
    let sseSeq = 10;

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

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
            admin: { username: "admin", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (p === "/api/v1/events/stream") {
        const readyFrame = `event: ready\ndata: ${JSON.stringify({ epoch: "e-track-a", latest_seq: sseSeq })}\n\n`;
        const extraFrames = queuedLiveEvents
          .splice(0, queuedLiveEvents.length)
          .map((ev) => {
            sseSeq += 1;
            return `data: ${JSON.stringify({ ...ev, seq: sseSeq })}\n\n`;
          })
          .join("");
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: readyFrame + extraFrames,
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

      if (p === "/api/v1/inbox/threads/acc-1/t-1/messages/search") {
        const q = url.searchParams.get("q") ?? "";
        const matches = q.toLowerCase().includes("hop dong")
          ? [
              {
                id: "m-hist-3",
                zalo_msg_id: "m-hist-3",
                account_id: "acc-1",
                thread_id: "t-1",
                sender_uid: "1001",
                sender_name: "Minh Work",
                is_self: true,
                sent_at: now - 3_400_000,
                snippet: "Đã nhận bản Hợp đồng bản PDF",
                match_source: "text",
                has_attachments: true,
                is_recalled: false,
              },
              {
                id: "m-hist-2",
                zalo_msg_id: "m-hist-2",
                account_id: "acc-1",
                thread_id: "t-1",
                sender_uid: "2001",
                sender_name: "Lan",
                is_self: false,
                sent_at: now - 3_500_000,
                snippet: "Ký kết Hợp đồng cung cấp dịch vụ 2027",
                match_source: "text",
                has_attachments: false,
                is_recalled: false,
              },
            ]
          : [];
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ matches, has_more: false, query: q }),
        });
        return;
      }

      if (p === "/api/v1/inbox/messages/search") {
        const q = url.searchParams.get("q") ?? "";
        const matches = q.toLowerCase().includes("duyet")
          ? [
              {
                id: "m-legal-42",
                zalo_msg_id: "m-legal-42",
                account_id: "acc-1",
                account_label: "Work Zalo",
                thread_id: "t-legal",
                thread_type: "user",
                thread_title: "Legal Partner",
                thread_avatar_url: "",
                sender_uid: "3001",
                sender_name: "Legal Partner",
                is_self: false,
                sent_at: now - 7_200_000,
                snippet: "Đã duyệt hợp đồng mới và gửi bản scan",
                match_source: "text",
                has_attachments: false,
                is_recalled: false,
              },
            ]
          : [];
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ matches, has_more: false, query: q }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-1/t-1/messages") {
        const aroundSentAt = url.searchParams.get("around_sent_at");
        const aroundMsgId = url.searchParams.get("around_msg_id");
        const afterSentAt = url.searchParams.get("after_sent_at");
        const beforeSentAt = url.searchParams.get("before_sent_at");
        if (aroundSentAt || aroundMsgId) {
          messageWindowRequests.push(`t-1:around:${aroundMsgId ?? ""}:${aroundSentAt ?? ""}`);
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              messages: historicalMessagesT1,
              has_more: true,
              has_more_older: true,
              has_more_newer: true,
              anchor_msg_id: aroundMsgId || "m-hist-2",
            }),
          });
          return;
        }
        if (afterSentAt) {
          messageWindowRequests.push(`t-1:after:${afterSentAt}`);
          const afterMs = Number(afterSentAt);
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              messages: [
                {
                  id: "m-hist-newer-1",
                  account_id: "acc-1",
                  thread_id: "t-1",
                  zalo_msg_id: "m-hist-newer-1",
                  sender_uid: "2001",
                  sender_name: "Lan",
                  msg_type: "text",
                  content_text: "Tin nhắn nối tiếp lịch sử",
                  media_extract: "",
                  is_self: false,
                  is_bot_sent: false,
                  sent_at: afterMs + 60_000,
                },
              ],
              has_more: true,
              has_more_older: false,
              has_more_newer: true,
            }),
          });
          return;
        }
        if (beforeSentAt) {
          messageWindowRequests.push(`t-1:before:${beforeSentAt}`);
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              messages: [],
              has_more: false,
              has_more_older: false,
              has_more_newer: false,
            }),
          });
          return;
        }
        messageWindowRequests.push("t-1:latest");
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: latestMessagesT1,
            has_more: false,
            has_more_older: false,
            has_more_newer: false,
          }),
        });
        return;
      }

      if (p === "/api/v1/inbox/threads/acc-1/t-legal/messages") {
        const aroundSentAt = url.searchParams.get("around_sent_at");
        const aroundMsgId = url.searchParams.get("around_msg_id");
        messageWindowRequests.push(`t-legal:around:${aroundMsgId ?? ""}:${aroundSentAt ?? ""}`);
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: legalHistoricalMessages,
            has_more: false,
            has_more_older: false,
            has_more_newer: false,
            anchor_msg_id: "m-legal-42",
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
    await expect(page.getByText("Latest squad ping").first()).toBeVisible();

    // 1. Toggle ThreadSearchBar via header button, close it, then reopen with Ctrl/Cmd+F
    const searchToggleBtn = page.getByRole("button", { name: "Search messages" });
    await searchToggleBtn.click();
    const inThreadInput = page.getByPlaceholder("Search in conversation…");
    await expect(inThreadInput).toBeVisible();
    await page.getByRole("button", { name: "Close search" }).click();
    await expect(inThreadInput).toBeHidden();

    await page.keyboard.press("ControlOrMeta+f");
    await expect(inThreadInput).toBeVisible();
    await expect(inThreadInput).toBeFocused();

    // 2. Search Vietnamese diacritic-insensitive query ("hop dong" -> "Hợp đồng") & verify <mark> highlight
    await inThreadInput.fill("hop dong");
    await expect(page.getByText("0 / 2")).toBeVisible();
    const stripMarks = page.locator("mark", { hasText: /Hợp đồng/i });
    await expect(stripMarks.first()).toBeVisible();

    // Step with Down / Up match navigation -> jumps to detached historical window
    await page.getByRole("button", { name: "Next match" }).click();
    await expect(page.getByText("1 / 2")).toBeVisible();
    await expect.poll(() =>
      messageWindowRequests.some((r) => r.startsWith("t-1:around:")),
    ).toBe(true);

    // Also step Down to the second match ("Ký kết Hợp đồng cung cấp dịch vụ 2027") and back Up
    await page.getByRole("button", { name: "Next match" }).click();
    await expect(page.getByText("2 / 2")).toBeVisible();
    await page.getByRole("button", { name: "Previous match" }).click();
    await expect(page.getByText("1 / 2")).toBeVisible();

    // Verify detached historical window content, <mark> highlight in bubble, and "Back to latest" banner
    const viewport = page.locator('[data-slot="message-scroller-viewport"]');
    await expect(viewport.getByText(/Ký kết.*2027/)).toBeVisible();
    await expect(viewport.locator("mark", { hasText: /Hợp đồng/i }).first()).toBeVisible();
    const backToLatestBtn = page.getByRole("button", { name: "Back to latest" });
    await expect(backToLatestBtn).toBeVisible();

    // 3. Push a live zalo.message while detached: thread rail preview updates, detached slice stays clean!
    const liveSentAt = Date.now();
    queuedLiveEvents.push({
      type: "zalo.message",
      account_id: "acc-1",
      timestamp: liveSentAt,
      payload: {
        message: {
          id: "m-live-99",
          account_id: "acc-1",
          thread_id: "t-1",
          zalo_msg_id: "m-live-99",
          sender_uid: "2001",
          sender_name: "Lan",
          msg_type: "text",
          content_text: "Live message must stay out of detached slice",
          media_extract: "",
          is_self: false,
          is_bot_sent: false,
          sent_at: liveSentAt,
        },
      },
    });
    // Wait for the next SSE reconnect cycle to deliver the queued event
    await expect
      .poll(() => queuedLiveEvents.length, { timeout: 10_000 })
      .toBe(0);
    await expect(viewport.getByText("Live message must stay out of detached slice")).toHaveCount(0);

    // 4. Click "Back to latest" -> restores latest tail and clears detached banner
    await backToLatestBtn.click();
    await expect(backToLatestBtn).toBeHidden();
    await expect(viewport.getByText("Latest squad ping")).toBeVisible();

    // Close in-thread search before testing global search
    await page.getByRole("button", { name: "Close search" }).click();

    // 5. Global search in ThreadRail when thread titles do NOT match ("duyet hop dong")
    await openMobileThreadRailIfNeeded(page);
    const railSearch = page.getByPlaceholder("Search conversations");
    await railSearch.fill("duyet hop dong");

    // Must NOT show empty state when message matches are present
    await expect(page.getByText("No matching conversations")).toHaveCount(0);
    const messagesList = page.getByRole("list", { name: "Messages" });
    await expect(messagesList.getByText("Legal Partner").first()).toBeVisible();
    await expect(messagesList.locator("mark", { hasText: /duyệt hợp đồng/i })).toBeVisible();

    // Click global search match -> deep-links into Legal Partner thread at m-legal-42
    await messagesList.getByRole("button").first().click();
    await expect(page.getByRole("heading", { name: "Legal Partner" })).toBeVisible();
    await expect(viewport.getByText(/Đã duyệt hợp đồng mới/)).toBeVisible();
    await expect.poll(() =>
      messageWindowRequests.some((r) => r.startsWith("t-legal:around:m-legal-42")),
    ).toBe(true);

    // Close search bar so we can re-verify Cmd+K deep-link cleanly from Product Squad
    await page.getByRole("button", { name: "Close search" }).click();
    await openMobileThreadRailIfNeeded(page);
    await railSearch.fill("");
    const productSquadBtn = page
      .getByRole("list", { name: "Conversation list" })
      .getByRole("button", { name: /Product Squad/ })
      .first();
    await expect(productSquadBtn).toBeVisible();
    await productSquadBtn.click();
    await expect(page.getByRole("heading", { name: "Product Squad" })).toBeVisible();

    // 6. Global search via Cmd+K CommandPalette -> CommandGroup "Messages" + deep-link
    await page.keyboard.press("ControlOrMeta+k");
    const cmdInput = page.getByPlaceholder("Jump to a view, account, or action…");
    await expect(cmdInput).toBeVisible();
    await cmdInput.fill("duyet hop dong");

    const dialog = page.getByRole("dialog");
    await expect(dialog.getByText("Messages", { exact: true })).toBeVisible();
    const cmdMatchItem = dialog.getByRole("option", { name: /Legal Partner/i });
    await expect(cmdMatchItem).toBeVisible();
    await cmdMatchItem.click();

    await expect(page.getByRole("heading", { name: "Legal Partner" })).toBeVisible();
    await expect(viewport.getByText(/Đã duyệt hợp đồng mới/)).toBeVisible();

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("Track C: custom animated sticker upload, composer GIF 'Send as sticker', and prefers-reduced-motion static thumb_url", async ({
    page,
  }) => {
    test.setTimeout(120_000);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const listeners = await attachSecurityListeners(page);
    const now = Date.now();
    let customStickerUploads = 0;
    let customStickerLinkPreviews = 0;
    const customStickerLinkUrls: string[] = [];
    const pngDataUrl = `data:image/png;base64,${VALID_1X1_PNG_BYTES.toString("base64")}`;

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
        thread_id: "t-1",
        thread_type: "user",
        display_name: "Lan Designer",
        avatar_url: "",
        mode: "copilot",
        takeover_until: 0,
        last_message: "Custom sticker",
        last_sent_at: now - 10_000,
        unread_count: 0,
        pending_approvals: 0,
        labels: [],
      },
    ];

    const messagesState = [
      {
        id: "m-stk-in-1",
        account_id: "acc-1",
        thread_id: "t-1",
        zalo_msg_id: "m-stk-in-1",
        sender_uid: "2001",
        sender_name: "Lan Designer",
        msg_type: "chat.photo",
        content_text: "",
        media_extract: "",
        is_self: false,
        is_bot_sent: false,
        sent_at: now - 20_000,
        attachments: [
          {
            id: "att-stk-in-1",
            kind: "sticker",
            url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=anim-webp",
            thumb_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=static-png",
            width: 256,
            height: 256,
            payload: { custom_sticker: true, p_sticker_type: 1 },
          },
        ],
      },
    ];

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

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
          body: 'event: ready\ndata: {"epoch":"e-track-c","latest_seq":1}\n\n',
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

      if (p === "/api/v1/inbox/threads/acc-1/t-1/messages") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: messagesState,
            has_more: false,
            has_more_older: false,
            has_more_newer: false,
          }),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/media/proxy") {
        await route.fulfill({
          status: 200,
          contentType: "image/png",
          body: VALID_1X1_PNG_BYTES,
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/stickers/categories") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ categories: [] }),
        });
        return;
      }

      if (
        p === "/api/v1/zalo/accounts/acc-1/stickers/suggestions" ||
        p === "/api/v1/zalo/accounts/acc-1/stickers/personalized"
      ) {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(
            p.endsWith("/suggestions") ? { keywords: [] } : { stickers: [] },
          ),
        });
        return;
      }

      if (p === "/api/v1/zalo/accounts/acc-1/threads/t-1/upload" && req.method() === "POST") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            file_id: "up-gif-1",
            file_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=uploaded-gif",
            file_name: "dance.gif",
            file_size: VALID_GIF89A_BYTES.length,
            mime_type: "image/gif",
            width: 128,
            height: 128,
          }),
        });
        return;
      }

      if (
        p === "/api/v1/zalo/accounts/acc-1/custom-sticker/preview" &&
        req.method() === "POST"
      ) {
        customStickerLinkPreviews += 1;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            preview_data_url: pngDataUrl,
            thumb_data_url: pngDataUrl,
            width: 256,
            height: 256,
            frame_count: 18,
            animated: true,
            byte_size: 42_000,
            source_host: "tenor.com",
            resolved_url: "https://media1.tenor.com/m/cat/vibe.gif",
          }),
        });
        return;
      }

      if (
        p === "/api/v1/zalo/accounts/acc-1/threads/t-1/send-custom-sticker" &&
        req.method() === "POST"
      ) {
        customStickerUploads += 1;
        const ct = req.headers()["content-type"] ?? "";
        if (ct.includes("application/json")) {
          const parsed = req.postDataJSON() as { url?: string };
          if (parsed?.url) customStickerLinkUrls.push(parsed.url);
        }
        const sentId = `m-stk-out-${customStickerUploads}`;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            message: {
              id: sentId,
              account_id: "acc-1",
              thread_id: "t-1",
              zalo_msg_id: sentId,
              sender_uid: "1001",
              sender_name: "Minh Work",
              msg_type: "chat.photo",
              content_text: "",
              media_extract: "",
              is_self: true,
              is_bot_sent: false,
              sent_at: Date.now(),
              delivery_status: "sent",
              attachments: [
                {
                  id: `att-${sentId}`,
                  kind: "sticker",
                  url: `/api/v1/zalo/accounts/acc-1/media/proxy?token=anim-out-${customStickerUploads}`,
                  thumb_url: `/api/v1/zalo/accounts/acc-1/media/proxy?token=static-out-${customStickerUploads}`,
                  width: 256,
                  height: 256,
                  payload: { custom_sticker: true, p_sticker_type: 1 },
                },
              ],
            },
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
    await expect(page.getByRole("heading", { name: "Lan Designer" })).toBeVisible();

    // 1. Verify prefers-reduced-motion selects static thumb_url for incoming custom animated sticker
    const viewport = page.locator('[data-slot="message-scroller-viewport"]');
    const incomingStickerImg = viewport.locator('img[alt="Sticker"]').first();
    await expect(incomingStickerImg).toBeVisible();
    await expect(incomingStickerImg).toHaveAttribute("src", /token=static-png/);

    // 2. Open Stickers popover and upload synthetic GIF via custom sticker FileInput
    await page.getByRole("button", { name: "Stickers" }).click();
    await expect(page.getByRole("button", { name: "Custom sticker", exact: true })).toBeVisible();
    await page
      .locator('input[type="file"][accept="image/gif,image/webp,image/png"]')
      .setInputFiles({
        name: "wave.gif",
        mimeType: "image/gif",
        buffer: VALID_GIF89A_BYTES,
      });

    await expect.poll(() => customStickerUploads).toBe(1);
    await expect(page.getByText("Custom sticker sent.").first()).toBeVisible();
    await expect(viewport.locator('img[alt="Sticker"]')).toHaveCount(2);
    await expect(viewport.locator('img[alt="Sticker"]').nth(1)).toHaveAttribute(
      "src",
      /token=static-out-1/,
    );

    // 3. Attach a .gif in composer and click "Send as sticker" quick action
    await page.locator('input[type="file"][multiple]').setInputFiles({
      name: "dance.gif",
      mimeType: "image/gif",
      buffer: VALID_GIF89A_BYTES,
    });
    await expect(page.getByText("dance.gif")).toBeVisible();
    const sendAsStickerBtn = page.getByRole("button", { name: "Send as sticker" });
    await expect(sendAsStickerBtn).toBeVisible();
    await sendAsStickerBtn.click();

    await expect.poll(() => customStickerUploads).toBe(2);
    await expect(page.getByText("dance.gif")).toHaveCount(0);
    await expect(viewport.locator('img[alt="Sticker"]')).toHaveCount(3);
    await expect(viewport.locator('img[alt="Sticker"]').nth(2)).toHaveAttribute(
      "src",
      /token=static-out-2/,
    );

    // 4. Open "From link" dialog, verify client validation rejects insecure/private URLs, then preview and send Tenor link
    await page.getByRole("button", { name: "Stickers" }).click();
    await page.getByRole("button", { name: "From link", exact: true }).click();
    const stickerLinkDialog = page.getByRole("dialog", { name: "Sticker from link" });
    await expect(stickerLinkDialog).toBeVisible();
    const linkInput = stickerLinkDialog.getByLabel("Sticker or GIF link");
    const sendStickerBtn = stickerLinkDialog.getByRole("button", { name: "Send sticker" });

    await linkInput.fill("http://media.giphy.com/media/abc/giphy.gif");
    await linkInput.blur();
    await expect(stickerLinkDialog.getByText("Use a secure HTTPS link.")).toBeVisible();
    await expect(sendStickerBtn).toBeDisabled();

    await linkInput.fill("https://127.0.0.1/secret.gif");
    await linkInput.blur();
    await expect(
      stickerLinkDialog.getByText("Only public internet links are supported."),
    ).toBeVisible();
    await expect(sendStickerBtn).toBeDisabled();

    await linkInput.fill("https://tenor.com/view/cat-vibe-gif-42");
    await stickerLinkDialog.getByRole("button", { name: "Preview sticker" }).click();
    await expect.poll(() => customStickerLinkPreviews).toBe(1);
    await expect(stickerLinkDialog.getByText("Animated")).toBeVisible();
    await expect(stickerLinkDialog.getByText("tenor.com")).toBeVisible();
    await expect(stickerLinkDialog.getByText("18 frames")).toBeVisible();
    await expect(sendStickerBtn).toBeEnabled();

    await sendStickerBtn.click();
    await expect.poll(() => customStickerUploads).toBe(3);
    expect(customStickerLinkUrls).toEqual(["https://media1.tenor.com/m/cat/vibe.gif"]);
    await expect(stickerLinkDialog).toBeHidden();
    await expect(viewport.locator('img[alt="Sticker"]')).toHaveCount(4);

    const axeRes = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeRes.violations).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });
});
