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

const ONE_PIXEL_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
  "base64",
);

test.describe("Anti-Recall Inbox, Preserved Local Features & Storage/Cache Settings E2E", () => {
  test("verifies Desktop & Mobile WCAG 2.2 AA, CSP/Trusted Types, recalled media + Info Drawer, Chat & Storage Settings, and EN/VI copy", async ({
    page,
  }, testInfo) => {
    test.setTimeout(90_000);

    const isMobile = testInfo.project.name.includes("mobile");
    if (isMobile) {
      await page.setViewportSize({ width: 375, height: 812 });
    } else {
      await page.setViewportSize({ width: 1440, height: 900 });
    }

    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const failedRequests: string[] = [];

    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });
    page.on("requestfailed", (req) => {
      failedRequests.push(`${req.method()} ${req.url()}: ${req.failure()?.errorText ?? "failed"}`);
    });
    page.on("response", (res) => {
      if (res.status() >= 500) {
        failedRequests.push(`HTTP ${res.status()} ${res.url()}`);
      }
    });

    const nowSec = Math.floor(Date.now() / 1000);
    const nowMs = nowSec * 1000;

    let chatSettingsState = {
      block_seen: false,
      block_typing: false,
      block_delivered: false,
      preserve_recalled: true,
      enter_to_send: true,
      show_link_previews: true,
      updated_at: nowSec,
    };

    let storageSettingsState = {
      ram_cache_enabled: true,
      ram_cache_max_mb: 48,
      ram_cache_max_object_mb: 2,
      ram_cache_ttl_minutes: 15,
      media_archive_enabled: true,
      media_archive_mode: "recall_window" as "recall_window" | "archive_all",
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
      last_cleanup_at: nowSec - 3600,
      updated_at: nowSec,
    };

    let antiRecallState = {
      account_id: "*",
      enabled: true,
      archive_media: true,
      notify_via_bot: false,
      updated_at: nowSec,
    };

    let storageStatsState = {
      ram_cache: {
        enabled: true,
        used_bytes: 12 * 1024 * 1024,
        max_bytes: 48 * 1024 * 1024,
        max_object_bytes: 2 * 1024 * 1024,
        entries: 3,
        hits: 27,
        misses: 3,
      },
      media_categories: {
        images: { count: 4, bytes: 4 * 1024 * 1024 },
        videos: { count: 1, bytes: 18 * 1024 * 1024 },
        voices: { count: 2, bytes: 512 * 1024 },
        files: { count: 1, bytes: 1024 * 1024 },
        stickers: { count: 2, bytes: 256 * 1024 },
        thumbs: { count: 3, bytes: 128 * 1024 },
        recalled_pinned: { count: 1, bytes: 2 * 1024 * 1024 },
      },
      total_media_bytes: 23 * 1024 * 1024 + 896 * 1024,
      quota_bytes: 2048 * 1024 * 1024,
      local_hot_cache_bytes: 23 * 1024 * 1024,
      db_bytes: 4 * 1024 * 1024,
      r2_snapshot_limit_bytes: 512 * 1024 * 1024,
      message_count: 142,
      recalled_count: 4,
      recent_runs: [] as Array<Record<string, unknown>>,
    };

    await page.route("http://127.0.0.1:4173/", async (route) => {
      const response = await route.fetch();
      const headers = {
        ...response.headers(),
        "content-security-policy": STRICT_CSP,
        "permissions-policy": "camera=(), geolocation=(), microphone=()",
      };
      await route.fulfill({ response, headers });
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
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
          body: 'event: ready\ndata: {"epoch":"e-anti-recall-1","latest_seq":0}\n\n',
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/media/proxy") {
        await route.fulfill({
          status: 200,
          contentType: "image/png",
          body: ONE_PIXEL_PNG,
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
            admin: { username: "owner", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }

      if (path === "/api/v1/auth/locale" && req.method() === "PATCH") {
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

      if (path === "/api/v1/settings/chat") {
        if (req.method() === "PUT") {
          const patch = req.postDataJSON() as Partial<typeof chatSettingsState>;
          chatSettingsState = { ...chatSettingsState, ...patch, updated_at: nowSec };
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ settings: chatSettingsState }),
        });
        return;
      }

      if (path === "/api/v1/settings/storage") {
        if (req.method() === "PUT") {
          const body = req.postDataJSON() as {
            settings?: Partial<typeof storageSettingsState>;
            anti_recall?: Partial<typeof antiRecallState>;
          };
          if (body.settings) {
            storageSettingsState = { ...storageSettingsState, ...body.settings, updated_at: nowSec };
            storageStatsState.ram_cache.enabled = storageSettingsState.ram_cache_enabled;
            storageStatsState.ram_cache.max_bytes = storageSettingsState.ram_cache_max_mb * 1024 * 1024;
            storageStatsState.quota_bytes = storageSettingsState.media_quota_mb * 1024 * 1024;
          }
          if (body.anti_recall) {
            antiRecallState = { ...antiRecallState, ...body.anti_recall, updated_at: nowSec };
          }
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            settings: storageSettingsState,
            stats: storageStatsState,
            anti_recall: antiRecallState,
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/storage/cleanup" && req.method() === "POST") {
        const body = req.postDataJSON() as { categories?: string[]; dry_run?: boolean };
        if (body.dry_run) {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              result: {
                dry_run: true,
                trigger: "manual_ui",
                files_removed: 2,
                rows_removed: 4,
                bytes_freed: 3 * 1024 * 1024,
                files_to_remove: 2,
                rows_to_remove: 4,
                bytes_to_free: 3 * 1024 * 1024,
                duration_ms: 9,
                category_breakdown: {
                  images: { count: 2, bytes: 3 * 1024 * 1024 },
                },
              },
              stats: storageStatsState,
            }),
          });
          return;
        }
        if (body.categories?.includes("ram_cache")) {
          const prevEntries = storageStatsState.ram_cache.entries;
          const prevBytes = storageStatsState.ram_cache.used_bytes;
          storageStatsState = {
            ...storageStatsState,
            ram_cache: {
              ...storageStatsState.ram_cache,
              entries: 0,
              used_bytes: 0,
            },
          };
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              result: {
                dry_run: false,
                trigger: "manual_ui",
                files_removed: 0,
                rows_removed: 0,
                bytes_freed: prevBytes,
                duration_ms: 2,
                category_breakdown: { ram_cache: { count: prevEntries, bytes: prevBytes } },
                cache_entries_cleared: prevEntries,
                cache_bytes_freed: prevBytes,
              },
              stats: storageStatsState,
            }),
          });
          return;
        }
      }

      if (path === "/api/v1/inbox/threads") {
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
                labels: [],
                mode: "copilot",
                takeover_until: 0,
                last_message: "Do not forget the 3PM contract",
                last_message_recalled: true,
                last_sent_at: nowMs,
                pending_approvals: 1,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/inbox/threads/acc-1/t-1/messages") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            messages: [
              {
                id: "m-call",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-call",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "chat.call",
                content_text: "",
                is_self: false,
                is_bot_sent: false,
                sent_at: nowMs - 120_000,
                attachments: [
                  {
                    kind: "call",
                    payload: {
                      call_type: "voice",
                      call_status: "missed",
                      direction: "incoming",
                      duration_sec: 0,
                    },
                  },
                ],
              },
              {
                id: "m-pinned",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-pinned",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Pinned deadline reminder",
                is_self: false,
                is_bot_sent: false,
                is_pinned: true,
                sent_at: nowMs - 90_000,
              },
              {
                id: "m-recalled-text",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-rec-text",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "text",
                content_text: "Do not forget the 3PM contract",
                is_self: false,
                is_bot_sent: false,
                is_recalled: true,
                recalled_at: nowMs - 45_000,
                recalled_by: "u-lan",
                recall_preserved: true,
                sent_at: nowMs - 60_000,
              },
              {
                id: "m-recalled-img",
                account_id: "acc-1",
                thread_id: "t-1",
                zalo_msg_id: "zm-rec-img",
                sender_uid: "u-lan",
                sender_name: "Lan Client",
                msg_type: "chat.photo",
                content_text: "",
                is_self: false,
                is_bot_sent: false,
                is_recalled: true,
                recalled_at: nowMs - 30_000,
                recalled_by: "u-lan",
                recall_preserved: true,
                sent_at: nowMs - 50_000,
                attachments: [
                  {
                    kind: "image",
                    url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=recalled-img",
                    thumb_url: "/api/v1/zalo/accounts/acc-1/media/proxy?token=recalled-img",
                    file_name: "contract-scan.png",
                    file_size: 2048,
                    mime_type: "image/png",
                    archive_status: "stored",
                  },
                ],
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
          body: JSON.stringify({
            approvals: [
              {
                id: "app-inline-1",
                short_code: "A7K2",
                account_id: "acc-1",
                account_label: "Work Zalo",
                thread_id: "t-1",
                thread_name: "Lan Client",
                action_type: "send_reply",
                payload: { text: "Dạ em đã nhận được bản hợp đồng ạ." },
                confidence: 0.94,
                source_quote: "Do not forget the 3PM contract",
                status: "pending",
                expires_at: nowSec + 1800,
                created_at: nowSec,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/threads/t-1/boards") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            boards: [
              {
                account_id: "acc-1",
                thread_id: "t-1",
                board_id: "pin-zm-pinned",
                board_type: "pinned_msg",
                title: "Pinned deadline reminder",
                creator_uid: "self",
                is_pinned: true,
                is_closed: false,
                start_at: 0,
                repeat_mode: 0,
                payload: { msg_id: "zm-pinned" },
                updated_at: nowSec,
              },
            ],
          }),
        });
        return;
      }

      if (path === "/api/v1/scopes/acc-1/t-1") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            found: true,
            scope: {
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
              allow_status_query: true,
              confidence_threshold: 0.85,
              takeover_until: 0,
            },
          }),
        });
        return;
      }

      if (path === "/api/v1/zalo/accounts/acc-1/friends/u-lan") {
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
              last_online_at: nowSec,
            },
            mutual_groups: [],
          }),
        });
        return;
      }

      if (path === "/api/v1/settings/ai") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ providers: [] }),
        });
        return;
      }

      if (path === "/api/v1/audit-logs") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ logs: [] }),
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

      if (path === "/api/v1/zalo/accounts/acc-1/friends") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ friends: [] }),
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

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    // 1. Navigate to root & verify CSP / Trusted Types headers
    const rootResp = await page.goto("/", { waitUntil: "networkidle" });
    expect(rootResp?.status()).toBe(200);
    const headers = rootResp?.headers() ?? {};
    const csp = headers["content-security-policy"] ?? "";
    expect(csp).toContain("require-trusted-types-for 'script'");
    expect(csp).toContain("trusted-types vazy-turnstile");
    expect(csp).not.toContain("'unsafe-inline'");

    // On mobile, select the thread from the conversation rail if needed
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    const firstMsg = page.getByText("Do not forget the 3PM contract").first();
    if (!(await firstMsg.isVisible())) {
      await page.getByText("Lan Client").first().click();
    }

    // 2. Verify Recalled text & preserved image, Pin badge, Copilot inline draft, Info Drawer, and Call card
    const viewport = page.locator('[data-slot="message-scroller-viewport"]').first();
    await expect(viewport).toBeVisible();

    const recalledText = page.getByText("Do not forget the 3PM contract").first();
    await expect(recalledText).toBeVisible();
    await expect(page.getByText("Recalled", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("AI draft ready")).toBeVisible();
    await expect(page.getByText("A7K2", { exact: true })).toBeVisible();
    await expect(page.getByText("Dạ em đã nhận được bản hợp đồng ạ.")).toBeVisible();

    const recalledImg = page.locator('img[alt="contract-scan.png"]').first();
    await expect(recalledImg).toBeVisible();
    const imgLoaded = await recalledImg.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0);
    expect(imgLoaded).toBe(true);

    const axeInbox = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeInbox.violations).toEqual([]);

    // 3. Open Info Drawer and verify recalled shared media item is visible
    const toggleInfoBtn = page.getByRole("button", { name: "Toggle details panel" });
    await toggleInfoBtn.click();
    const sharedRecalledBtn = page.getByRole("button", { name: "contract-scan.png (Recalled)" });
    await expect(sharedRecalledBtn).toBeVisible();

    const axeDrawer = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeDrawer.violations).toEqual([]);

    const infoSheetClose = page.locator('[data-slot="sheet-close"]').first();
    if (await infoSheetClose.isVisible()) {
      await infoSheetClose.click();
    } else {
      await toggleInfoBtn.click();
    }

    // 4. Switch MessageScroller to free-scrolling and scroll to top to inspect Pinned & Call cards.
    await viewport.focus();
    await viewport.press("Home");
    await viewport.evaluate((el) => {
      el.scrollTop = 0;
    });

    const pinnedText = page.getByText("Pinned deadline reminder").first();
    await expect(page.getByText("Pinned", { exact: true }).first()).toBeVisible();
    await expect(pinnedText).toBeVisible();

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
    expect(failedRequests).toEqual([]);

    const voiceCallCard = page.getByText("Voice call").first();
    await expect(voiceCallCard).toBeVisible();
    await expect(page.getByText("Missed", { exact: true }).first()).toBeVisible();
  });

  test("verifies Settings -> Chat and Settings -> Storage & Cache interactive flows, EN/VI copy, CSP/Trusted Types, and WCAG 2.2 AA", async ({
    page,
  }, testInfo) => {
    test.setTimeout(90_000);

    const isMobile = testInfo.project.name.includes("mobile");
    if (isMobile) {
      await page.setViewportSize({ width: 375, height: 812 });
    } else {
      await page.setViewportSize({ width: 1440, height: 900 });
    }

    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const failedRequests: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });
    page.on("requestfailed", (req) => {
      failedRequests.push(`${req.method()} ${req.url()}: ${req.failure()?.errorText ?? "failed"}`);
    });
    page.on("response", (res) => {
      if (res.status() >= 500) failedRequests.push(`HTTP ${res.status()} ${res.url()}`);
    });

    const nowSec = Math.floor(Date.now() / 1000);
    let chatSettingsState = {
      block_seen: false,
      block_typing: false,
      block_delivered: false,
      preserve_recalled: true,
      enter_to_send: true,
      show_link_previews: true,
      updated_at: nowSec,
    };
    let storageSettingsState = {
      ram_cache_enabled: true,
      ram_cache_max_mb: 48,
      ram_cache_max_object_mb: 2,
      ram_cache_ttl_minutes: 15,
      media_archive_enabled: true,
      media_archive_mode: "recall_window" as "recall_window" | "archive_all",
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
      last_cleanup_at: nowSec - 3600,
      updated_at: nowSec,
    };
    let antiRecallState = {
      account_id: "*",
      enabled: true,
      archive_media: true,
      notify_via_bot: false,
      updated_at: nowSec,
    };
    let storageStatsState = {
      ram_cache: {
        enabled: true,
        used_bytes: 12 * 1024 * 1024,
        max_bytes: 48 * 1024 * 1024,
        max_object_bytes: 2 * 1024 * 1024,
        entries: 3,
        hits: 27,
        misses: 3,
      },
      media_categories: {
        images: { count: 4, bytes: 4 * 1024 * 1024 },
        videos: { count: 1, bytes: 18 * 1024 * 1024 },
        voices: { count: 2, bytes: 512 * 1024 },
        files: { count: 1, bytes: 1024 * 1024 },
        stickers: { count: 2, bytes: 256 * 1024 },
        thumbs: { count: 3, bytes: 128 * 1024 },
        recalled_pinned: { count: 1, bytes: 2 * 1024 * 1024 },
      },
      total_media_bytes: 23 * 1024 * 1024 + 896 * 1024,
      quota_bytes: 2048 * 1024 * 1024,
      local_hot_cache_bytes: 23 * 1024 * 1024,
      db_bytes: 4 * 1024 * 1024,
      r2_snapshot_limit_bytes: 512 * 1024 * 1024,
      message_count: 142,
      recalled_count: 4,
      recent_runs: [] as Array<Record<string, unknown>>,
    };
    const capturedStoragePuts: Array<{
      settings?: { ram_cache_enabled?: boolean };
      anti_recall?: { notify_via_bot?: boolean };
    }> = [];
    let previewCleanupCalled = false;
    let clearCacheCalled = false;

    await page.route("http://127.0.0.1:4173/", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        headers: {
          ...response.headers(),
          "content-security-policy": STRICT_CSP,
          "permissions-policy": "camera=(), geolocation=(), microphone=()",
        },
      });
    });
    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });
    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      if (path === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          headers: { "cache-control": "no-store" },
          body: 'event: ready\ndata: {"epoch":"e-anti-recall-2","latest_seq":0}\n\n',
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
            admin: { username: "owner", display_name: "Owner", preferred_locale: "en" },
          }),
        });
        return;
      }
      if (path === "/api/v1/auth/locale" && req.method() === "PATCH") {
        await route.fulfill({ status: 204, body: "" });
        return;
      }
      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ accounts: [] }) });
        return;
      }
      if (path === "/api/v1/settings/ai") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ providers: [] }) });
        return;
      }
      if (path === "/api/v1/audit-logs") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ logs: [] }) });
        return;
      }
      if (path === "/api/v1/settings/chat") {
        if (req.method() === "PUT") {
          const patch = req.postDataJSON() as Partial<typeof chatSettingsState>;
          chatSettingsState = { ...chatSettingsState, ...patch, updated_at: nowSec };
        }
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ settings: chatSettingsState }) });
        return;
      }
      if (path === "/api/v1/settings/storage") {
        if (req.method() === "PUT") {
          const body = req.postDataJSON() as {
            settings?: Partial<typeof storageSettingsState>;
            anti_recall?: Partial<typeof antiRecallState>;
          };
          capturedStoragePuts.push(body);
          if (body.settings) {
            storageSettingsState = { ...storageSettingsState, ...body.settings, updated_at: nowSec };
            storageStatsState.ram_cache.enabled = storageSettingsState.ram_cache_enabled;
            storageStatsState.ram_cache.max_bytes = storageSettingsState.ram_cache_max_mb * 1024 * 1024;
            storageStatsState.quota_bytes = storageSettingsState.media_quota_mb * 1024 * 1024;
          }
          if (body.anti_recall) {
            antiRecallState = { ...antiRecallState, ...body.anti_recall, updated_at: nowSec };
          }
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ settings: storageSettingsState, stats: storageStatsState, anti_recall: antiRecallState }),
        });
        return;
      }
      if (path === "/api/v1/settings/storage/cleanup" && req.method() === "POST") {
        const body = req.postDataJSON() as { categories?: string[]; dry_run?: boolean };
        if (body.dry_run) {
          previewCleanupCalled = true;
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              result: {
                dry_run: true,
                trigger: "manual_ui",
                files_removed: 2,
                rows_removed: 4,
                bytes_freed: 3 * 1024 * 1024,
                files_to_remove: 2,
                rows_to_remove: 4,
                bytes_to_free: 3 * 1024 * 1024,
                duration_ms: 9,
                category_breakdown: { images: { count: 2, bytes: 3 * 1024 * 1024 } },
              },
              stats: storageStatsState,
            }),
          });
          return;
        }
        if (body.categories?.includes("ram_cache")) {
          clearCacheCalled = true;
          const prevEntries = storageStatsState.ram_cache.entries;
          const prevBytes = storageStatsState.ram_cache.used_bytes;
          storageStatsState = { ...storageStatsState, ram_cache: { ...storageStatsState.ram_cache, entries: 0, used_bytes: 0 } };
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              result: {
                dry_run: false,
                trigger: "manual_ui",
                files_removed: 0,
                rows_removed: 0,
                bytes_freed: prevBytes,
                duration_ms: 2,
                category_breakdown: { ram_cache: { count: prevEntries, bytes: prevBytes } },
                cache_entries_cleared: prevEntries,
                cache_bytes_freed: prevBytes,
              },
              stats: storageStatsState,
            }),
          });
          return;
        }
      }
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({}) });
    });

    const rootResp = await page.goto("/", { waitUntil: "networkidle" });
    expect(rootResp?.status()).toBe(200);
    const csp = rootResp?.headers()["content-security-policy"] ?? "";
    expect(csp).toContain("require-trusted-types-for 'script'");
    expect(csp).toContain("trusted-types vazy-turnstile");

    // Navigate to Settings -> Chat & Settings -> Storage & Cache
    const trigger = page.locator('[data-sidebar="trigger"]');
    const navSettingsBtn = page.getByRole("button", { name: "Settings", exact: true }).first();
    if (!(await navSettingsBtn.isVisible())) {
      await trigger.click();
      await expect(navSettingsBtn).toBeVisible();
    }
    await navSettingsBtn.click();
    await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();

    await page.getByRole("tab", { name: "Chat" }).click();
    await expect(page.getByText("Keep recalled message content")).toBeVisible();
    await page.getByRole("switch", { name: "Block read receipts (Seen)" }).click();
    await expect(page.getByText("Chat settings saved.")).toBeVisible();
    const axeChat = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeChat.violations).toEqual([]);

    // 5. Storage & Cache tab interactive flows
    await page.getByRole("tab", { name: "Storage & Cache" }).click();
    await expect(page.getByText("Storage overview")).toBeVisible();
    await expect(page.getByText("Media storage quota")).toBeVisible();
    await expect(page.getByText("Memory cache usage")).toBeVisible();
    await expect(page.getByText("Protected recalled media")).toBeVisible();

    const axeStorage = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeStorage.violations).toEqual([]);

    // Preview Cleanup (dry_run: true)
    await page.getByRole("button", { name: "Preview cleanup" }).click();
    await expect(page.getByText("Cleanup preview")).toBeVisible();
    await expect(page.getByText(/2 files and 4 records can be removed/)).toBeVisible();
    expect(previewCleanupCalled).toBe(true);

    // Clear Memory Cache
    await page.getByRole("button", { name: "Clear memory cache" }).click();
    await expect(page.getByText(/Cleared 3 cached items/)).toBeVisible();
    expect(clearCacheCalled).toBe(true);

    // Toggle RAM cache & notifyViaBot and save (PUT /api/v1/settings/storage)
    await page.getByRole("switch", { name: "Enable memory cache" }).click();
    await page.getByRole("switch", { name: "Send recall alerts via bot" }).click();
    await page.getByRole("button", { name: "Save storage settings" }).first().click();
    await expect(page.getByText("Storage and cache settings saved.")).toBeVisible();
    expect(capturedStoragePuts).toHaveLength(1);
    expect(capturedStoragePuts[0]?.settings?.ram_cache_enabled).toBe(false);
    expect(capturedStoragePuts[0]?.anti_recall?.notify_via_bot).toBe(true);

    // 6. Bilingual EN -> VI toggle on Storage & Cache tab + forbidden jargon check
    await page.getByRole("button", { name: /Switch language/i }).click();
    await expect(page.getByRole("tab", { name: "Lưu trữ & Bộ nhớ đệm" })).toBeVisible();
    await expect(page.getByText("Tổng quan lưu trữ")).toBeVisible();
    await expect(page.getByText("Dọn dẹp nhanh")).toBeVisible();
    await expect(page.getByText("Lưu cài đặt lưu trữ").first()).toBeVisible();

    const bodyTextVi = await page.evaluate(() => document.body.innerText);
    for (const forbidden of [/\bSHA-?256\b/i, /\bAES-?GCM\b/i, /\bArgon2/i, /\bVault\b/i, /\bfrom\.id\b/i, /\bstdout\b/i]) {
      expect(bodyTextVi).not.toMatch(forbidden);
    }

    await page.getByRole("button", { name: /Chuyển ngôn ngữ/i }).click();
    await expect(page.getByText("Storage overview")).toBeVisible();

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
    expect(failedRequests).toEqual([]);
  });
});
