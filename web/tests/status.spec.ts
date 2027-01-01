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

const FORBIDDEN_SECRET_LITERALS = [
  "vazy-secret-master-key-do-not-leak",
  "sk-gemini-secret-123456",
  "bot999:SECRET_BOT_TOKEN",
  "socks5://proxyuser:proxypass@10.0.0.9:1080",
  "SuperSecretAdminPass!123",
  "vazy-turnstile-secret-xyz",
  "session-token-raw-abcdef",
];

interface StatusFixtureOptions {
  collectedAtMs?: number;
  uptimeSeconds?: number;
  ramHits?: number;
  ramMisses?: number;
  ramEntries?: number;
  dbPingMs?: number;
  wsPingMs?: number | null;
  pendingApprovals?: number;
  auditTotal?: number;
  auditSummary?: string;
  botSentCount?: number;
  r2SyncConfigured?: boolean;
  emptyConnections?: boolean;
  unavailableSubsystems?: boolean;
}

function buildStatusPayload(opts: StatusFixtureOptions = {}) {
  const nowSec = Math.floor(Date.now() / 1000);
  const collectedAtMs = opts.collectedAtMs ?? Date.now();
  const ramHits = opts.ramHits ?? 120;
  const ramMisses = opts.ramMisses ?? 15;
  const hitRate = ramHits + ramMisses > 0 ? ramHits / (ramHits + ramMisses) : 0;
  const r2Configured = opts.r2SyncConfigured ?? false;

  return {
    runtime: {
      collected_at: collectedAtMs,
      collected_in_ms: 3.15,
      started_at: collectedAtMs - (opts.uptimeSeconds ?? 3661) * 1000,
      uptime_seconds: opts.uptimeSeconds ?? 3661,
      go_version: "go1.27.5",
      goroutines: 42,
      memory_alloc_bytes: 28_311_552,
      memory_sys_bytes: 67_108_864,
      timezone: "Asia/Ho_Chi_Minh",
      active_operator_sessions: 1,
      deployment: {
        r2_sync_configured: r2Configured,
        r2_blobs_configured: false,
        ai_gateway_configured: false,
        turnstile_enabled: true,
        setup_code_required: false,
      },
    },
    logs: {
      runtime_stream: {
        status: "unavailable",
        reason: "streamed_to_process_stderr",
      },
      audit_logs: {
        status: "available",
        total_count: opts.auditTotal ?? 14,
        recent: [
          {
            id: "aud-1",
            event_type: "auth.login",
            account_id: null,
            actor: "admin",
            summary: opts.auditSummary ?? "Operator signed in",
            created_at: nowSec - 120,
          },
          {
            id: "aud-2",
            event_type: "zalo.connected",
            account_id: "acc-1",
            actor: "system",
            summary: "Account Work Zalo connected",
            created_at: nowSec - 60,
          },
        ],
      },
      cleanup_runs: opts.unavailableSubsystems
        ? { status: "unavailable", recent: [] }
        : {
            status: "available",
            recent: [
              {
                id: "cln-1",
                trigger: "scheduled",
                categories: ["images", "videos"],
                older_than_days: 30,
                files_removed: 3,
                rows_removed: 12,
                bytes_freed: 1_048_576,
                duration_ms: 48,
                created_at: nowSec - 1800,
              },
            ],
          },
    },
    cache: {
      status: opts.unavailableSubsystems ? "unavailable" : "available",
      caches: opts.unavailableSubsystems
        ? []
        : [
            {
              name: "media_proxy_ram",
              enabled: true,
              instrumented: true,
              entries: opts.ramEntries ?? 18,
              used_bytes: 4_194_304,
              max_bytes: 67_108_864,
              max_object_bytes: 8_388_608,
              ttl_seconds: 900,
              hits: ramHits,
              misses: ramMisses,
              hit_rate: hitRate,
            },
            {
              name: "zalo_friends_cache",
              enabled: true,
              instrumented: false,
              entries: 0,
              used_bytes: 0,
              max_bytes: 0,
              max_object_bytes: 0,
              ttl_seconds: 300,
              hits: 0,
              misses: 0,
              hit_rate: null,
            },
            {
              name: "ai_provider_cache",
              enabled: true,
              instrumented: false,
              entries: 0,
              used_bytes: 0,
              max_bytes: 0,
              max_object_bytes: 0,
              ttl_seconds: 300,
              hits: 0,
              misses: 0,
              hit_rate: null,
            },
          ],
      event_replay_ring: {
        status: "available",
        capacity: 1024,
        buffered_count: 42,
        latest_seq: 128,
        oldest_seq: 87,
      },
      sqlite_pool: {
        open_connections: 2,
        in_use: 1,
        idle: 1,
        wait_count: 0,
        wait_duration_ms: 0,
      },
      local_hot_cache: opts.unavailableSubsystems
        ? { status: "unavailable", bytes: null }
        : { status: "available", bytes: 12_582_912 },
    },
    queue: {
      status: "available",
      bounded_queues: [
        {
          name: "zalobot_webhook",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: opts.unavailableSubsystems ? 0 : 1,
          capacity: 256,
          workers: opts.unavailableSubsystems ? 0 : 4,
          in_flight: null,
          note: "",
        },
        {
          name: "ai_coalescer",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: opts.unavailableSubsystems ? 0 : 2,
          capacity: 256,
          workers: opts.unavailableSubsystems ? 0 : 1,
          in_flight: null,
          note: "",
        },
        {
          name: "ai_embeddings",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: 0,
          capacity: 256,
          workers: opts.unavailableSubsystems ? 0 : 2,
          in_flight: null,
          note: "",
        },
        {
          name: "media_archiver_high",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: 0,
          capacity: 256,
          workers: opts.unavailableSubsystems ? 0 : 3,
          in_flight: opts.unavailableSubsystems ? 0 : 1,
          note: "",
        },
        {
          name: "media_archiver_normal",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: opts.unavailableSubsystems ? 0 : 3,
          capacity: 128,
          workers: opts.unavailableSubsystems ? 0 : 3,
          in_flight: opts.unavailableSubsystems ? 0 : 1,
          note: "",
        },
        {
          name: "zalo_events",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: 0,
          capacity: 512,
          workers: opts.unavailableSubsystems ? 0 : 1,
          in_flight: null,
          note: "",
        },
        {
          name: "ai_recall_notify",
          status: opts.unavailableSubsystems ? "unavailable" : "available",
          depth: opts.unavailableSubsystems ? 0 : 1,
          capacity: null,
          workers: opts.unavailableSubsystems ? 0 : 1,
          in_flight: null,
          note: "unbounded",
        },
      ],
      persisted_queues: {
        approvals: {
          pending: opts.pendingApprovals ?? 2,
          approved: 9,
          rejected: 1,
          expired: 0,
          failed: 0,
        },
        tasks: {
          new: 3,
          in_progress: 2,
          waiting: 1,
          done: 8,
          overdue: 0,
          archived: 4,
          pending_confirmations: 1,
        },
        media_blobs: {
          pending: 0,
          downloading: 0,
          stored: 25,
          failed: 0,
          too_large: 0,
        },
      },
    },
    quota: {
      media_storage: opts.unavailableSubsystems
        ? {
            status: "unavailable",
            used_bytes: 0,
            quota_bytes: 0,
            utilization_pct: 0,
            high_watermark_pct: 85,
            low_watermark_pct: 70,
            archive_enabled: false,
            archive_mode: "local",
          }
        : {
            status: "available",
            used_bytes: 52_428_800,
            quota_bytes: 536_870_912,
            utilization_pct: 9.77,
            high_watermark_pct: 85,
            low_watermark_pct: 70,
            archive_enabled: false,
            archive_mode: "local",
          },
      r2_snapshot: opts.unavailableSubsystems
        ? {
            status: "unavailable",
            db_bytes: 0,
            limit_bytes: 536_870_912,
            utilization_pct: 0,
            sync_configured: false,
          }
        : {
            status: r2Configured ? "available" : "unconfigured",
            db_bytes: 8_388_608,
            limit_bytes: 536_870_912,
            utilization_pct: 1.56,
            sync_configured: r2Configured,
          },
      zalo_antiban_hourly: opts.unavailableSubsystems
        ? { status: "unavailable", accounts: [] }
        : {
            status: "available",
            accounts: opts.emptyConnections
              ? []
              : [
                  {
                    account_id: "acc-1",
                    label: "Work Zalo",
                    writes_last_hour: 4,
                    max_writes_per_hour: 40,
                    destructive_last_hour: 0,
                    max_destructive_per_hour: 5,
                    bucket_tokens: 9,
                    bucket_capacity: 10,
                    breaker_state: "closed",
                    open_until: 0,
                  },
                ],
          },
      zalobot_monthly: opts.unavailableSubsystems
        ? { status: "unavailable", bots: [] }
        : {
            status: "available",
            bots: opts.emptyConnections
              ? []
              : [
                  {
                    bot_id: "bot-1",
                    label: "Ops Bot",
                    quota_month: "2026-12",
                    monthly_sent_count: opts.botSentCount ?? 37,
                    limit: null,
                    status: "running",
                  },
                ],
          },
      ai_provider_quota: {
        status: "unavailable",
        reason: "provider_billing_quota_not_instrumented",
      },
    },
    token_metrics: {
      usage_metering: {
        status: "unavailable",
        reason: "llm_token_metering_not_instrumented",
      },
      configured_providers: [
        {
          id: "gemini",
          display_name: "Google Gemini",
          provider_type: "gemini",
          triage_model: "gemini-decision-2",
          reasoner_model: "gemini-helium",
          embedding_model: "gemini-embedding-2",
          has_api_key: true,
          is_default: true,
          enabled: true,
        },
      ],
      vector_index: {
        message_vectors: 142,
        kb_vectors: 28,
        kb_documents: 5,
      },
    },
    connection_status: {
      database: {
        status: "available",
        driver: "sqlite_wasm",
        message_count: 320,
        recalled_count: 2,
        write_epoch: 42,
      },
      realtime_hub: {
        status: "available",
        active_clients: 1,
        latest_seq: 128,
      },
      zalo_accounts: opts.unavailableSubsystems
        ? { status: "unavailable", accounts: [] }
        : {
            status: "available",
            accounts: opts.emptyConnections
              ? []
              : [
                  {
                    id: "acc-1",
                    label: "Work Zalo",
                    display_name: "Minh Nguyen",
                    color_tag: "blue",
                    status: "connected",
                    enabled: true,
                    has_session: true,
                    has_proxy: false,
                    last_connected_at: nowSec - 60,
                    last_error: "",
                    breaker_state: "closed",
                    ws_connected: true,
                    sync_in_flight: false,
                    sync_mode: "",
                  },
                ],
          },
      zalo_bots: opts.unavailableSubsystems
        ? { status: "unavailable", bots: [] }
        : {
            status: "available",
            bots: opts.emptyConnections
              ? []
              : [
                  {
                    id: "bot-1",
                    label: "Ops Bot",
                    username: "vazy_ops_bot",
                    mode: "polling",
                    bound_account_id: null,
                    status: "running",
                    enabled: true,
                    webhook_configured: false,
                    owner_count: 1,
                    last_error: "",
                  },
                ],
          },
    },
    ping_latency: {
      probes: [
        {
          id: "database_ping",
          status: "available",
          latency_ms: opts.dbPingMs ?? 1.42,
          reason: "",
        },
        {
          id: "status_collection",
          status: "available",
          latency_ms: 3.15,
          reason: "",
        },
        {
          id: "realtime_ws_ping",
          status: opts.wsPingMs === null ? "unavailable" : "available",
          latency_ms: opts.wsPingMs === null ? null : (opts.wsPingMs ?? 4.8),
          reason: opts.wsPingMs === null ? "no_active_ws_clients" : "",
        },
        {
          id: "zalo_ws_ping",
          status: "unavailable",
          latency_ms: null,
          reason: "not_instrumented",
        },
        {
          id: "zalobot_api_ping",
          status: "unavailable",
          latency_ms: null,
          reason: "active_probing_disabled_on_readonly_status",
        },
        {
          id: "ai_provider_ping",
          status: "unavailable",
          latency_ms: null,
          reason: "active_probing_disabled_on_readonly_status",
        },
        {
          id: "r2_gateway_ping",
          status: "unavailable",
          latency_ms: null,
          reason: "active_probing_disabled_on_readonly_status",
        },
      ],
    },
  };
}

async function attachSecurityAndTelemetryListeners(page: Page) {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  const cspViolations: string[] = [];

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
      const recorded = await page.evaluate(() => {
        return (
          (window as unknown as { __vazyCspViolations?: string[] }).__vazyCspViolations ?? []
        );
      });
      cspViolations.push(...recorded);
      return cspViolations;
    },
  };
}

async function installBaseRoutes(
  page: Page,
  options: {
    initialized: boolean;
    authenticated: boolean;
    locale?: "en" | "vi";
    onStatusGet?: (reqIndex: number) => { status: number; body: unknown };
    onMutatingRequest?: (method: string, path: string) => void;
    initialDebugEnabled?: boolean;
    onDebugMutated?: (event: string) => void;
  },
) {
  let { initialized, authenticated } = options;
  let currentLocale: "en" | "vi" = options.locale ?? "en";
  let statusCalls = 0;
  let debugGetCalls = 0;
  let debugLogsGetCalls = 0;
  let debugState = {
    enabled: options.initialDebugEnabled ?? false,
    env_forced: false,
    expires_at: options.initialDebugEnabled ? Date.now() + 30 * 60_000 : 0,
    remaining_sec: options.initialDebugEnabled ? 1800 : 0,
    buffered_count: options.initialDebugEnabled ? 2 : 0,
  };
  let debugEntries: Array<{
    timestamp: string;
    level: string;
    message: string;
    attrs?: Record<string, unknown>;
  }> = options.initialDebugEnabled
    ? [
        {
          timestamp: new Date(Date.now() - 5000).toISOString(),
          level: "DEBUG",
          message: "zalo wire message structure",
          attrs: {
            account_id: "acc-1",
            thread_type: "group",
            msg_type: "chat.photo",
            top_fields: ["content", "msgId"],
            has_webp: true,
          },
        },
        {
          timestamp: new Date(Date.now() - 2000).toISOString(),
          level: "DEBUG",
          message: "media proxy decision",
          attrs: {
            cache_hit: false,
            detected_mime: "image/webp",
            status_code: 200,
          },
        },
      ]
    : [];

  // Enforce strict Trusted Types CSP & Permissions-Policy on HTML document navigations
  await page.route("http://127.0.0.1:4173/**", async (route) => {
    const req = route.request();
    if (req.resourceType() !== "document") {
      await route.continue();
      return;
    }
    const response = await route.fetch();
    const headers = {
      ...response.headers(),
      "content-security-policy": STRICT_CSP,
      "permissions-policy": "camera=(), geolocation=(), microphone=()",
    };
    await route.fulfill({ response, headers });
  });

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

  await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
    ws.onMessage(() => {});
  });

  await page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const method = req.method();

    if (
      method !== "GET" &&
      method !== "HEAD" &&
      path !== "/api/v1/auth/login" &&
      path !== "/api/v1/auth/locale"
    ) {
      options.onMutatingRequest?.(method, path);
    }

    if (path === "/api/v1/events/stream") {
      await route.fulfill({
        status: 200,
        contentType: "text/event-stream; charset=utf-8",
        headers: { "cache-control": "no-store" },
        body: 'event: ready\ndata: {"epoch":"e-status-1","latest_seq":128}\n\n',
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
            ? {
                admin: {
                  username: "admin",
                  display_name: "Owner",
                  preferred_locale: currentLocale,
                },
              }
            : {}),
        }),
      });
      return;
    }

    if (path === "/api/v1/auth/login" && method === "POST") {
      const body = req.postDataJSON() as { turnstile_token?: string };
      expect(body.turnstile_token).toBe("mock-turnstile-token");
      authenticated = true;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          admin: {
            username: "admin",
            display_name: "Owner",
            preferred_locale: currentLocale,
          },
          csrf_ok: true,
        }),
      });
      return;
    }

    if (path === "/api/v1/auth/locale" && method === "PATCH") {
      const body = req.postDataJSON() as { preferred_locale?: "en" | "vi" };
      if (body.preferred_locale === "en" || body.preferred_locale === "vi") {
        currentLocale = body.preferred_locale;
      }
      await route.fulfill({ status: 204, body: "" });
      return;
    }

    if (path === "/api/v1/system/status") {
      if (method !== "GET") {
        await route.fulfill({
          status: 405,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "method_not_allowed", message: "Method not allowed" } }),
        });
        return;
      }
      if (!authenticated) {
        await route.fulfill({
          status: 401,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "unauthorized", message: "Authentication required" } }),
        });
        return;
      }
      statusCalls += 1;
      const custom = options.onStatusGet?.(statusCalls);
      if (custom) {
        await route.fulfill({
          status: custom.status,
          contentType: "application/json",
          body: JSON.stringify(custom.body),
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(buildStatusPayload()),
      });
      return;
    }

    if (path === "/api/v1/settings/debug") {
      if (!authenticated) {
        await route.fulfill({
          status: 401,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "unauthorized", message: "Authentication required" } }),
        });
        return;
      }
      if (method === "GET") {
        debugGetCalls += 1;
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ debug: debugState }),
        });
        return;
      }
      if (method === "PUT") {
        const body = req.postDataJSON() as { enabled?: boolean; duration_minutes?: number };
        const enabled = Boolean(body?.enabled);
        const mins =
          body?.duration_minutes === 15 ||
          body?.duration_minutes === 30 ||
          body?.duration_minutes === 60
            ? body.duration_minutes
            : 30;
        options.onDebugMutated?.(`put:${enabled}:${mins}`);
        if (enabled) {
          debugEntries = [
            {
              timestamp: new Date(Date.now() - 4000).toISOString(),
              level: "DEBUG",
              message: "zalo wire message structure",
              attrs: {
                account_id: "acc-1",
                thread_type: "group",
                msg_type: "chat.photo",
                top_fields: ["content", "msgId"],
                has_webp: true,
              },
            },
            {
              timestamp: new Date(Date.now() - 1500).toISOString(),
              level: "DEBUG",
              message: "media proxy decision",
              attrs: {
                cache_hit: true,
                detected_mime: "image/webp",
                status_code: 200,
              },
            },
          ];
          debugState = {
            enabled: true,
            env_forced: false,
            expires_at: Date.now() + mins * 60_000,
            remaining_sec: mins * 60,
            buffered_count: debugEntries.length,
          };
        } else {
          debugEntries = [];
          debugState = {
            enabled: false,
            env_forced: false,
            expires_at: 0,
            remaining_sec: 0,
            buffered_count: 0,
          };
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ debug: debugState }),
        });
        return;
      }
    }

    if (path === "/api/v1/system/debug-logs") {
      if (!authenticated) {
        await route.fulfill({
          status: 401,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "unauthorized", message: "Authentication required" } }),
        });
        return;
      }
      if (method === "GET") {
        debugLogsGetCalls += 1;
        if (debugState.enabled && debugLogsGetCalls >= 4 && debugEntries.length === 2) {
          debugEntries = [
            ...debugEntries,
            {
              timestamp: new Date().toISOString(),
              level: "DEBUG",
              message: "zalo custom sticker upload",
              attrs: {
                account_id: "acc-1",
                thread_type: "user",
                frame_count: 12,
                dimensions: "256x256",
              },
            },
          ];
          debugState = { ...debugState, buffered_count: debugEntries.length };
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            enabled: debugState.enabled,
            entries: debugState.enabled ? debugEntries : [],
          }),
        });
        return;
      }
      if (method === "DELETE") {
        options.onDebugMutated?.("delete_logs");
        debugEntries = [];
        debugState = { ...debugState, buffered_count: 0 };
        await route.fulfill({ status: 204, body: "" });
        return;
      }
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

    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({}),
    });
  });

  return {
    getStatusCalls: () => statusCalls,
    getDebugGetCalls: () => debugGetCalls,
    getDebugLogsGetCalls: () => debugLogsGetCalls,
  };
}

async function navigateToStatusViaSidebar(page: Page) {
  const trigger = page.locator('[data-sidebar="trigger"]');
  const mobileSheet = page.locator('[data-mobile="true"]');
  const navBtn = page
    .getByRole("button", { name: /^(?:System status|Trạng thái hệ thống)(?:\s|$)/ })
    .first();
  if (await mobileSheet.isVisible()) {
    await expect(mobileSheet).toBeHidden();
  }
  if (!(await navBtn.isVisible())) {
    await trigger.click();
    await expect(navBtn).toBeVisible();
  }
  await navBtn.click();
  await expect(page).toHaveURL(/\/status$/);
  await expect(
    page.getByRole("heading", { name: /^(?:System status|Trạng thái hệ thống)$/ }),
  ).toBeVisible();
}

async function assertNoSecretsInDomOrStorage(page: Page) {
  const foundLeak = await page.evaluate((secrets) => {
    const bodyText = document.body.innerText ?? "";
    const html = document.documentElement.innerHTML ?? "";
    for (const secret of secrets) {
      if (bodyText.includes(secret) || html.includes(secret)) {
        return `dom:${secret}`;
      }
    }
    const scanStorage = (st: Storage, label: string) => {
      for (let i = 0; i < st.length; i += 1) {
        const key = st.key(i) ?? "";
        const val = st.getItem(key) ?? "";
        for (const secret of secrets) {
          if (key.includes(secret) || val.includes(secret)) {
            return `${label}:${secret}`;
          }
        }
      }
      return null;
    };
    return scanStorage(window.localStorage, "localStorage") ?? scanStorage(window.sessionStorage, "sessionStorage");
  }, FORBIDDEN_SECRET_LITERALS);

  expect(foundLeak).toBeNull();
}

test.describe("System Status Page (/status — Read-Only, Telemetry, Refresh, A11y & CSP)", () => {
  test("rejects unauthenticated access (401 + login gate), authenticates, navigates via sidebar, and leaks zero secrets", async ({
    page,
  }) => {
    const listeners = await attachSecurityAndTelemetryListeners(page);
    const mutatingCalls: string[] = [];

    const controller = await installBaseRoutes(page, {
      initialized: true,
      authenticated: false,
      onMutatingRequest: (method, path) => mutatingCalls.push(`${method} ${path}`),
    });

    // Direct navigation to /status while unauthenticated must gate to Login and never call/render status telemetry
    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "Sign in to Vazy" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "System status" })).toHaveCount(0);
    expect(controller.getStatusCalls()).toBe(0);

    // Unauthenticated GET /api/v1/system/status must fail closed with 401
    const unauthRes = await page.evaluate(async () => {
      const res = await fetch("/api/v1/system/status", { credentials: "same-origin" });
      return { status: res.status, body: await res.json() };
    });
    expect(unauthRes.status).toBe(401);
    expect(unauthRes.body).toMatchObject({ error: { code: "unauthorized" } });
    // Chromium logs a 401 console error for the deliberate fetch probe; clear that expected probe message
    listeners.consoleErrors.length = 0;

    // Sign in with Turnstile under strict Trusted Types CSP
    await expect(page.locator('[data-slot="turnstile-widget"]')).toBeVisible();
    await page.getByLabel("Username").fill("admin");
    await page.getByLabel("Password").fill("SuperSecretAdminPass!123");
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

    // Navigate to System status via sidebar
    await navigateToStatusViaSidebar(page);
    expect(controller.getStatusCalls()).toBe(1);

    // Confirm real telemetry is visible and zero secrets leak into DOM or web storage
    await expect(page.getByText("Work Zalo").first()).toBeVisible();
    await expect(page.getByText("Google Gemini").first()).toBeVisible();
    await assertNoSecretsInDomOrStorage(page);
    expect(mutatingCalls).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("renders all 7 telemetry categories, explicit unavailable/unconfigured states, zero mutating controls, and WCAG 2.2 AA", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const listeners = await attachSecurityAndTelemetryListeners(page);
    const mutatingCalls: string[] = [];

    await installBaseRoutes(page, {
      initialized: true,
      authenticated: true,
      onMutatingRequest: (method, path) => mutatingCalls.push(`${method} ${path}`),
    });

    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();

    // Verify full-view admin layout stretches across wide viewports without legacy max-w-7xl clamping
    const originalViewport = page.viewportSize();
    if (originalViewport && originalViewport.width >= 1280) {
      await page.setViewportSize({ width: 1720, height: originalViewport.height });
      const metrics = await page.evaluate(() => {
        const main = document.getElementById("main-content");
        const rect = main?.getBoundingClientRect();
        return {
          mainWidth: rect?.width ?? 0,
          overflowX: document.documentElement.scrollWidth - window.innerWidth,
        };
      });
      expect(metrics.mainWidth).toBeGreaterThan(1350);
      expect(metrics.overflowX).toBeLessThanOrEqual(1);
      await page.setViewportSize(originalViewport);
    }

    // All 7 telemetry categories must be rendered on the page
    await expect(page.getByRole("heading", { name: /Connection/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Ping|Latency/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Cache/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Queue/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Quota/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Token/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Log/i }).first()).toBeVisible();

    // 1. Summary KPI & Connection status tabs (Accounts, Bots, Services)
    await expect(page.getByText("1/1 accounts · 1/1 bots")).toBeVisible();
    await expect(page.getByText("Work Zalo").first()).toBeVisible();
    await expect(page.getByText("Minh Nguyen").first()).toBeVisible();
    await page.getByRole("tab", { name: /Bots/i }).click();
    await expect(page.getByText("Ops Bot").first()).toBeVisible();
    await expect(page.getByText(/vazy_ops_bot/).first()).toBeVisible();
    await expect(page.locator('[data-status-indicator]', { hasText: "Running" }).first()).toBeVisible();
    await page.getByRole("tab", { name: /Services/i }).click();
    await expect(page.getByText(/epoch 42|320 messages/i).first()).toBeVisible();
    await expect(page.locator('[data-status-indicator]', { hasText: "Available" }).first()).toBeVisible();
    await page.getByRole("tab", { name: /Accounts/i }).click();

    // 2. Ping & Latency: live probes + explicit unavailable reasons for unprobed external targets
    await expect(page.getByText(/1\.4\s*ms/).first()).toBeVisible();
    await expect(page.getByText(/3\.2\s*ms/).first()).toBeVisible();
    await expect(page.getByText(/4\.8\s*ms/).first()).toBeVisible();

    // 3. Cache: instrumented media RAM cache + uninstrumented flush-only caches
    await expect(page.getByText(/Media proxy RAM/i).first()).toBeVisible();
    await expect(page.getByText("120").first()).toBeVisible();

    // 4. Queue: bounded queues + persisted counts
    await expect(page.getByText(/Bot webhook delivery/i).first()).toBeVisible();

    // 5. Quota: local media quota + unconfigured R2 snapshot + unavailable AI provider quota
    await expect(page.getByText(/\(10%\)|9\.8%/).first()).toBeVisible();

    // 6. Token Metrics: explicit unavailable metering + configured provider inventory & vector counts
    await expect(page.getByText("Google Gemini").first()).toBeVisible();
    await expect(page.getByText("gemini-helium").first()).toBeVisible();
    await expect(page.getByText("142").first()).toBeVisible();

    // 7. Logs: explicit unavailable runtime stream + Audit / Cleanup tabs
    await expect(page.getByText("Operator signed in").first()).toBeVisible();
    await page.getByRole("tab", { name: /Cleanup/i }).click();
    await expect(page.getByText(/Scheduled/i).first()).toBeVisible();
    await page.getByRole("tab", { name: /Audit/i }).click();

    // Explicit unavailable / unconfigured indicators must be visible across uninstrumented categories
    const unavailableMatches = await page
      .getByText(/unavailable|not instrumented|unconfigured/i)
      .count();
    expect(unavailableMatches).toBeGreaterThanOrEqual(5);

    // Zero mutating operational controls inside <main>
    const mutatingButtons = await page
      .locator("main")
      .getByRole("button", {
        name: /flush|purge|cleanup|clear cache|reconnect|disconnect|restart|reset|delete|remove|test webhook|probe/i,
      })
      .count();
    expect(mutatingButtons).toBe(0);
    expect(mutatingCalls).toEqual([]);

    // Last-updated <time dateTime="..."> must carry a valid dateTime attribute
    const timeEl = page.locator("main time[datetime]").first();
    await expect(timeEl).toBeVisible();
    const dtAttr = await timeEl.getAttribute("datetime");
    expect(dtAttr).toBeTruthy();

    // WCAG 2.2 AA Axe scan on /status (Desktop & Mobile projects)
    const statusAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(statusAxe.violations).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("handles graceful unavailable/empty subsystem states without fabricating numbers", async ({
    page,
  }) => {
    const listeners = await attachSecurityAndTelemetryListeners(page);

    await installBaseRoutes(page, {
      initialized: true,
      authenticated: true,
      onStatusGet: () => ({
        status: 200,
        body: buildStatusPayload({
          wsPingMs: null,
          emptyConnections: true,
          unavailableSubsystems: true,
        }),
      }),
    });

    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();

    const unavailableCount = await page
      .getByText(/unavailable|not instrumented|unconfigured/i)
      .count();
    expect(unavailableCount).toBeGreaterThanOrEqual(7);

    const statusAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(statusAxe.violations).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("manual refresh fetches fresh telemetry in place, preserves view on transient error, and performs zero mutations", async ({
    page,
  }) => {
    const listeners = await attachSecurityAndTelemetryListeners(page);
    const mutatingCalls: string[] = [];
    const baseMs = Date.now() - 60_000;

    const controller = await installBaseRoutes(page, {
      initialized: true,
      authenticated: true,
      onMutatingRequest: (method, path) => mutatingCalls.push(`${method} ${path}`),
      onStatusGet: (callIndex) => {
        if (callIndex === 1) {
          return {
            status: 200,
            body: buildStatusPayload({
              collectedAtMs: baseMs,
              ramHits: 120,
              dbPingMs: 1.42,
              botSentCount: 37,
              auditSummary: "Initial snapshot audit entry",
            }),
          };
        }
        if (callIndex === 2) {
          return {
            status: 500,
            body: {
              error: { code: "status_error", message: "Temporary telemetry failure" },
            },
          };
        }
        return {
          status: 200,
          body: buildStatusPayload({
            collectedAtMs: baseMs + 45_000,
            ramHits: 245,
            dbPingMs: 2.08,
            botSentCount: 49,
            auditSummary: "Refreshed snapshot audit entry",
          }),
        };
      },
    });

    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();
    await expect(page.getByText("Initial snapshot audit entry")).toBeVisible();
    await expect(page.getByText("120").first()).toBeVisible();

    const refreshBtn = page.getByRole("button", { name: /^Refresh$/i });
    await expect(refreshBtn).toBeVisible();

    // Refresh attempt #1 fails with 500 -> existing rendered telemetry stays in place
    await refreshBtn.click();
    expect(controller.getStatusCalls()).toBe(2);
    await expect(page.getByText("Temporary telemetry failure").first()).toBeVisible();
    await expect(page.getByText("Initial snapshot audit entry")).toBeVisible();
    await expect(page.getByText("120").first()).toBeVisible();
    expect(listeners.consoleErrors).toEqual([
      "Failed to load resource: the server responded with a status of 500 (Internal Server Error)",
    ]);
    listeners.consoleErrors.length = 0;

    // Refresh attempt #2 succeeds -> updates values & timestamp in place without full-page unmount
    await refreshBtn.click();
    expect(controller.getStatusCalls()).toBe(3);
    await expect(page.getByText("Refreshed snapshot audit entry")).toBeVisible();
    await expect(page.getByText("245").first()).toBeVisible();
    await expect(page.getByText(/2\.1\s*ms/).first()).toBeVisible();

    expect(mutatingCalls).toEqual([]);
    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("supports full English and Vietnamese localization with zero Axe WCAG 2.2 AA violations", async ({
    page,
  }) => {
    const listeners = await attachSecurityAndTelemetryListeners(page);

    await installBaseRoutes(page, {
      initialized: true,
      authenticated: true,
      locale: "en",
    });

    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();

    const enAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(enAxe.violations).toEqual([]);

    // Switch EN -> VI
    await page.getByRole("button", { name: /Switch language: Tiếng Việt/i }).click();
    await expect(page.getByRole("heading", { name: "Trạng thái hệ thống" })).toBeVisible();
    await expect(page.getByRole("button", { name: /^Làm mới$/i })).toBeVisible();
    await expect(page.getByRole("heading", { name: /Kết nối/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Hàng đợi/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Hạn mức/i }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: /Nhật ký/i }).first()).toBeVisible();

    const viAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(viAxe.violations).toEqual([]);

    // Switch VI -> EN
    await page.getByRole("button", { name: /Chuyển ngôn ngữ: English/i }).click();
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });

  test("toggles runtime Debug Mode, selects duration, shows countdown, inspects Debug trace tab, and clears logs (WCAG 2.2 AA & CSP)", async ({
    page,
  }) => {
    const listeners = await attachSecurityAndTelemetryListeners(page);
    const debugMutations: string[] = [];

    const controller = await installBaseRoutes(page, {
      initialized: true,
      authenticated: true,
      onDebugMutated: (ev) => debugMutations.push(ev),
    });

    await page.goto("/status");
    await expect(page.getByRole("heading", { name: "System status" })).toBeVisible();

    const debugSwitch = page.getByRole("switch", { name: "Debug logging" });
    await expect(debugSwitch).toBeVisible();
    await expect(debugSwitch).not.toBeChecked();
    await expect(page.getByText("Off", { exact: true }).first()).toBeVisible();

    // Verify Debug trace tab shows disabled empty state initially
    await page.getByRole("tab", { name: /Debug trace/i }).click();
    await expect(page.getByText("Debug logging is off")).toBeVisible();
    await expect(page.getByRole("button", { name: "Clear log" })).toBeDisabled();

    // Select 15 minutes duration before enabling (and verify 60m option is available)
    const durationTrigger = page.locator("#status-debug-duration");
    await expect(durationTrigger).toBeEnabled();
    await durationTrigger.click();
    await expect(page.getByRole("option", { name: "60 minutes" })).toBeVisible();
    await page.getByRole("option", { name: "15 minutes" }).click();

    // Toggle Debug Mode ON -> Active badge, buffered count badge, countdown badge, and duration selector locked
    await debugSwitch.click();
    await expect.poll(() => debugMutations.includes("put:true:15")).toBe(true);
    await expect(debugSwitch).toBeChecked();
    await expect(page.getByText("Active", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("2 entries")).toBeVisible();
    await expect(page.getByText(/Turns off in \d{2}:\d{2}/)).toBeVisible();
    await expect(durationTrigger).toBeDisabled();

    // Verify sanitized trace entries render in Debug trace tab
    await expect(page.getByText(/zalo wire message structure/).first()).toBeVisible();
    await expect(page.getByText(/media proxy decision/).first()).toBeVisible();

    // Refresh trace pulls updated entries
    const prevLogsCalls = controller.getDebugLogsGetCalls();
    await page.getByRole("button", { name: "Refresh trace" }).click();
    await expect.poll(() => controller.getDebugLogsGetCalls()).toBeGreaterThan(prevLogsCalls);
    await expect(page.getByText(/zalo custom sticker upload/).first()).toBeVisible();
    await expect(page.getByText("3 entries")).toBeVisible();

    // Clear log empties ring buffer and shows active empty state
    const clearBtn = page.getByRole("button", { name: "Clear log" });
    await expect(clearBtn).toBeEnabled();
    await clearBtn.click();
    await expect.poll(() => debugMutations.includes("delete_logs")).toBe(true);
    await expect(page.getByText("No trace entries yet")).toBeVisible();

    // Toggle Debug Mode OFF -> Off badge, countdown cleared, duration selector re-enabled
    await debugSwitch.click();
    await expect.poll(() => debugMutations.includes("put:false:30")).toBe(true);
    await expect(debugSwitch).not.toBeChecked();
    await expect(page.getByText("Off", { exact: true }).first()).toBeVisible();
    await expect(page.getByText(/Turns off in \d{2}:\d{2}/)).toHaveCount(0);
    await expect(durationTrigger).toBeEnabled();
    await expect(page.getByText("Debug logging is off")).toBeVisible();

    const statusAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(statusAxe.violations).toEqual([]);

    expect(await listeners.collectCspViolations()).toEqual([]);
    expect(listeners.consoleErrors).toEqual([]);
    expect(listeners.pageErrors).toEqual([]);
  });
});
