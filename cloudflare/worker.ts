import { DurableObject, WorkerEntrypoint } from "cloudflare:workers";

const KEEPALIVE_INTERVAL_MS = 5 * 60 * 1000;
const INACTIVITY_TIMEOUT_MS = 600_000;
const ACTIVITY_TOUCH_THROTTLE_MS = 60_000;
const CONTAINER_READY_TIMEOUT_MS = 15_000;
const MAX_SNAPSHOT_BYTES = 512 * 1024 * 1024;
const MAX_BLOB_BYTES = 512 * 1024 * 1024;
const SNAPSHOT_KEY = "snapshots/vazy.db.enc";
const BLOB_KEY_REGEX = /^blobs\/(?:sticker|[0-9a-f]{32})\/[0-9a-f]{2}\/[0-9a-f]{64}\.vzb$/;

function hasUnsafePathChars(value: string): boolean {
  return (
    value.includes("%") ||
    value.includes("..") ||
    value.includes("\\") ||
    value.includes("\0")
  );
}

type ParsedByteRange =
  | { kind: "span"; start: number; end?: number }
  | { kind: "suffix"; suffix: number };

function parseSingleByteRange(header: string): ParsedByteRange | null {
  const trimmed = header.trim();
  if (!trimmed.toLowerCase().startsWith("bytes=")) {
    return null;
  }
  const spec = trimmed.slice(6).trim();
  if (!spec || spec.includes(",")) {
    return null;
  }
  const dash = spec.indexOf("-");
  if (dash < 0) {
    return null;
  }
  const left = spec.slice(0, dash).trim();
  const right = spec.slice(dash + 1).trim();
  if (left === "" && right === "") {
    return null;
  }
  if (left === "") {
    if (!/^\d+$/.test(right)) return null;
    const suffix = Number.parseInt(right, 10);
    if (!Number.isSafeInteger(suffix) || suffix <= 0) return null;
    return { kind: "suffix", suffix };
  }
  if (!/^\d+$/.test(left)) return null;
  const start = Number.parseInt(left, 10);
  if (!Number.isSafeInteger(start) || start < 0) return null;
  if (right === "") {
    return { kind: "span", start };
  }
  if (!/^\d+$/.test(right)) return null;
  const end = Number.parseInt(right, 10);
  if (!Number.isSafeInteger(end) || end < start) return null;
  return { kind: "span", start, end };
}

function parseNonNegativeInt(raw: string | null | undefined): number {
  if (!raw) return 0;
  const trimmed = raw.trim();
  if (!/^\d{1,16}$/.test(trimmed)) return 0;
  const parsed = Number.parseInt(trimmed, 10);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : 0;
}

function parseStrictContentLength(raw: string | null): number | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!/^\d{1,16}$/.test(trimmed)) return null;
  const parsed = Number.parseInt(trimmed, 10);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : null;
}

function buildCsp(url: URL): string {
  const wsProto = url.protocol === "https:" ? "wss:" : "ws:";
  const wsOrigin = `${wsProto}//${url.host}`;
  return [
    "default-src 'self'",
    "script-src 'self' https://challenges.cloudflare.com",
    "script-src-elem 'self' https://challenges.cloudflare.com",
    "style-src 'self'",
    "style-src-elem 'self'",
    "img-src 'self' data: blob:",
    "media-src 'self' blob:",
    "font-src 'self'",
    `connect-src 'self' ${wsOrigin} https://challenges.cloudflare.com`,
    "frame-src https://challenges.cloudflare.com",
    "object-src 'none'",
    "base-uri 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
    "require-trusted-types-for 'script'",
    "trusted-types vazy-turnstile",
  ].join("; ");
}

function withSecurityHeaders(
  url: URL,
  response: Response,
  env: Cloudflare.Env,
): Response {
  const headers = new Headers(response.headers);
  const allowMicRecording = env.VAZY_ALLOW_MIC_RECORDING === "true";
  headers.set("Content-Security-Policy", buildCsp(url));
  if (url.protocol === "https:") {
    headers.set("Strict-Transport-Security", "max-age=31536000; includeSubDomains");
  }
  headers.set("X-Frame-Options", "DENY");
  headers.set("X-Content-Type-Options", "nosniff");
  headers.set("Cross-Origin-Opener-Policy", "same-origin");
  headers.set("Cross-Origin-Resource-Policy", "same-origin");
  headers.set("Referrer-Policy", "strict-origin-when-cross-origin");
  headers.set(
    "Permissions-Policy",
    allowMicRecording
      ? "camera=(), geolocation=(), microphone=(self)"
      : "camera=(), geolocation=(), microphone=()",
  );
  headers.set("Vary", "Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site, Origin, Accept-Encoding");
  headers.set(
    "Cache-Control",
    response.ok && url.pathname.startsWith("/assets/")
      ? "public, max-age=31536000, immutable"
      : "no-cache",
  );
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

async function waitForContainerReady(
  port: Fetcher,
  timeoutMs: number,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  let delayMs = 150;
  while (Date.now() < deadline) {
    try {
      const res = await port.fetch("http://vazy.internal/healthz");
      if (res.ok) {
        await res.body?.cancel();
        return;
      }
      await res.body?.cancel();
    } catch {
      // Container HTTP listener still starting
    }
    const remaining = deadline - Date.now();
    if (remaining <= 0) break;
    await new Promise<void>((resolve) =>
      setTimeout(resolve, Math.min(delayMs, remaining)),
    );
    delayMs = Math.min(500, Math.round(delayMs * 1.5));
  }
  throw new Error("Timed out waiting for Vazy container /healthz readiness");
}

export class R2StateGateway extends WorkerEntrypoint<Cloudflare.Env> {
  override async fetch(request: Request): Promise<Response> {
    const rawPathPart = request.url.split("?")[0] ?? request.url;
    if (request.url.includes("\0") || hasUnsafePathChars(rawPathPart)) {
      return new Response("Bad Request", { status: 400 });
    }
    const url = new URL(request.url);
    if (url.pathname === `/${SNAPSHOT_KEY}`) {
      return this.handleSnapshot(request, url);
    }
    if (url.pathname === "/blobs") {
      return this.handleListBlobs(request, url);
    }
    if (url.pathname.startsWith("/blobs/")) {
      return this.handleBlob(request, url);
    }
    return new Response("Not Found", { status: 404 });
  }

  private async handleSnapshot(request: Request, url: URL): Promise<Response> {
    if (request.method === "GET") {
      const object = await this.env.VAZY_STATE.get(SNAPSHOT_KEY);
      if (!object) {
        return new Response("Snapshot not found", { status: 404 });
      }
      const headers = new Headers();
      object.writeHttpMetadata(headers);
      headers.set("Content-Type", "application/octet-stream");
      headers.set("ETag", object.httpEtag);
      return new Response(object.body, { status: 200, headers });
    }

    if (request.method === "PUT") {
      if (!request.body) {
        return new Response("Missing snapshot body", { status: 400 });
      }
      const rawContentLength = request.headers.get("Content-Length");
      if (!rawContentLength || !/^\d+$/.test(rawContentLength.trim())) {
        return new Response("Content-Length header is required", { status: 411 });
      }
      const contentLength = parseStrictContentLength(rawContentLength);
      if (contentLength === null || contentLength > MAX_SNAPSHOT_BYTES) {
        return new Response("Snapshot exceeds maximum size", { status: 413 });
      }
      const incomingGen = parseNonNegativeInt(url.searchParams.get("gen"));
      const incomingEpoch = parseNonNegativeInt(
        request.headers.get("X-Vazy-Snapshot-Epoch"),
      );

      // Fence writes against stale container generations or out-of-order epochs,
      // and enforce atomic CAS via R2 onlyIf ETag precondition.
      const existing = await this.env.VAZY_STATE.head(SNAPSHOT_KEY);
      if (existing?.customMetadata) {
        const storedGen = parseNonNegativeInt(existing.customMetadata["generation"]);
        const storedEpoch = parseNonNegativeInt(existing.customMetadata["epoch"]);
        if (
          incomingGen < storedGen ||
          (incomingGen === storedGen && incomingEpoch < storedEpoch)
        ) {
          return new Response("Stale snapshot generation or epoch", { status: 409 });
        }
      }

      const written = await this.env.VAZY_STATE.put(SNAPSHOT_KEY, request.body, {
        onlyIf: existing ? { etagMatches: existing.etag } : { etagDoesNotMatch: "*" },
        httpMetadata: { contentType: "application/octet-stream" },
        customMetadata: {
          generation: String(incomingGen),
          epoch: String(incomingEpoch),
        },
      });
      if (written === null) {
        return new Response("Concurrent snapshot write conflict", { status: 409 });
      }
      return new Response(null, { status: 204 });
    }

    return new Response("Method Not Allowed", { status: 405 });
  }

  private async handleListBlobs(request: Request, url: URL): Promise<Response> {
    if (request.method !== "GET") {
      return new Response("Method Not Allowed", { status: 405 });
    }
    if (hasUnsafePathChars(url.pathname)) {
      return new Response("Bad Request", { status: 400 });
    }
    const prefix = url.searchParams.get("prefix") ?? "blobs/";
    if (hasUnsafePathChars(prefix) || !prefix.startsWith("blobs/")) {
      return new Response("Invalid prefix", { status: 400 });
    }
    const rawLimit = url.searchParams.get("limit");
    let limit = 500;
    if (rawLimit !== null) {
      if (!/^\d+$/.test(rawLimit)) {
        return new Response("Invalid limit", { status: 400 });
      }
      limit = Math.min(500, Math.max(1, Number.parseInt(rawLimit, 10)));
    }
    const cursor = url.searchParams.get("cursor");
    const listed = await this.env.VAZY_STATE.list({
      prefix,
      limit,
      ...(cursor ? { cursor } : {}),
    });
    return Response.json({
      keys: listed.objects.map((o) => ({ key: o.key, size: o.size })),
      truncated: listed.truncated,
      cursor: listed.truncated ? listed.cursor : "",
    });
  }

  private async handleBlob(request: Request, url: URL): Promise<Response> {
    if (hasUnsafePathChars(url.pathname)) {
      return new Response("Bad Request", { status: 400 });
    }
    const key = url.pathname.slice(1); // strip leading '/'
    if (!BLOB_KEY_REGEX.test(key)) {
      return new Response("Not Found", { status: 404 });
    }

    if (request.method === "HEAD") {
      const obj = await this.env.VAZY_STATE.head(key);
      if (!obj) {
        return new Response("Not Found", { status: 404 });
      }
      const headers = new Headers();
      headers.set("Content-Type", "application/octet-stream");
      headers.set("Content-Length", String(obj.size));
      headers.set("Accept-Ranges", "bytes");
      headers.set("ETag", obj.httpEtag);
      return new Response(null, { status: 200, headers });
    }

    if (request.method === "GET") {
      const rangeHeader = request.headers.get("Range");
      if (!rangeHeader) {
        const obj = await this.env.VAZY_STATE.get(key);
        if (!obj) {
          return new Response("Not Found", { status: 404 });
        }
        const headers = new Headers();
        headers.set("Content-Type", "application/octet-stream");
        headers.set("Content-Length", String(obj.size));
        headers.set("Accept-Ranges", "bytes");
        headers.set("ETag", obj.httpEtag);
        return new Response(obj.body, { status: 200, headers });
      }

      const parsed = parseSingleByteRange(rangeHeader);
      if (!parsed) {
        return new Response("Invalid Range header", { status: 416 });
      }
      const r2Range: R2Range =
        parsed.kind === "suffix"
          ? { suffix: parsed.suffix }
          : parsed.end !== undefined
            ? { offset: parsed.start, length: parsed.end - parsed.start + 1 }
            : { offset: parsed.start };

      const obj = await this.env.VAZY_STATE.get(key, { range: r2Range });
      if (!obj) {
        return new Response("Not Found", { status: 404 });
      }

      let startOffset = 0;
      let length = 0;
      if (parsed.kind === "suffix") {
        length = Math.min(parsed.suffix, obj.size);
        startOffset = obj.size - length;
      } else {
        if (parsed.start >= obj.size) {
          await obj.body?.cancel();
          return new Response("Range Not Satisfiable", {
            status: 416,
            headers: { "Content-Range": `bytes */${obj.size}` },
          });
        }
        startOffset = parsed.start;
        const requestedEnd =
          parsed.end !== undefined ? Math.min(parsed.end, obj.size - 1) : obj.size - 1;
        length = requestedEnd - startOffset + 1;
      }
      if (length <= 0) {
        await obj.body?.cancel();
        return new Response("Range Not Satisfiable", {
          status: 416,
          headers: { "Content-Range": `bytes */${obj.size}` },
        });
      }

      const headers = new Headers();
      headers.set("Content-Type", "application/octet-stream");
      headers.set("Content-Length", String(length));
      headers.set(
        "Content-Range",
        `bytes ${startOffset}-${startOffset + length - 1}/${obj.size}`,
      );
      headers.set("Accept-Ranges", "bytes");
      headers.set("ETag", obj.httpEtag);
      return new Response(obj.body, { status: 206, headers });
    }

    if (request.method === "PUT") {
      if (!request.body) {
        return new Response("Missing blob body", { status: 400 });
      }
      const rawContentLength = request.headers.get("Content-Length");
      if (!rawContentLength || !/^\d+$/.test(rawContentLength.trim())) {
        return new Response("Content-Length header is required", { status: 411 });
      }
      const contentLength = parseStrictContentLength(rawContentLength);
      if (contentLength === null || contentLength > MAX_BLOB_BYTES) {
        return new Response("Blob exceeds maximum size", { status: 413 });
      }
      await this.env.VAZY_STATE.put(key, request.body, {
        httpMetadata: { contentType: "application/octet-stream" },
      });
      return new Response(null, { status: 204 });
    }

    if (request.method === "DELETE") {
      await this.env.VAZY_STATE.delete(key);
      return new Response(null, { status: 204 });
    }

    return new Response("Method Not Allowed", { status: 405 });
  }
}

export class VazyRuntimeDO extends DurableObject<Cloudflare.Env> {
  private started = false;
  private ready = false;
  private lastActivityTouchMs = 0;
  private startPromise: Promise<NonNullable<typeof this.ctx.container>> | null = null;
  private leaseTableInitialized = false;

  private nextLeaseGeneration(): number {
    if (!this.leaseTableInitialized) {
      this.ctx.storage.sql.exec(`
        CREATE TABLE IF NOT EXISTS runtime_lease (
          id INTEGER PRIMARY KEY CHECK (id = 1),
          generation INTEGER NOT NULL,
          updated_at INTEGER NOT NULL
        )
      `);
      this.leaseTableInitialized = true;
    }

    const now = Date.now();
    const rows = this.ctx.storage.sql
      .exec<{ generation: number }>("SELECT generation FROM runtime_lease WHERE id = 1")
      .toArray();
    const nextGen = (rows[0]?.generation ?? 0) + 1;

    this.ctx.storage.sql.exec(
      `INSERT INTO runtime_lease (id, generation, updated_at)
       VALUES (1, ?, ?)
       ON CONFLICT(id) DO UPDATE SET generation = excluded.generation, updated_at = excluded.updated_at`,
      nextGen,
      now,
    );
    return nextGen;
  }

  private async ensureContainerRunning(): Promise<NonNullable<typeof this.ctx.container>> {
    const container = this.ctx.container;
    if (!container) {
      throw new Error("Container binding is unavailable on VazyRuntimeDO");
    }

    if (this.started && this.ready && container.running) {
      const now = Date.now();
      if (now - this.lastActivityTouchMs >= ACTIVITY_TOUCH_THROTTLE_MS) {
        this.lastActivityTouchMs = now;
        this.ctx.waitUntil(
          container.setInactivityTimeout(INACTIVITY_TIMEOUT_MS).catch(() => {
            this.lastActivityTouchMs = 0;
          }),
        );
      }
      return container;
    }

    if (this.startPromise) {
      return this.startPromise;
    }

    this.startPromise = this.bootContainer(container).finally(() => {
      this.startPromise = null;
    });
    return this.startPromise;
  }

  private async bootContainer(
    container: NonNullable<typeof this.ctx.container>,
  ): Promise<NonNullable<typeof this.ctx.container>> {
    if (!container.running) {
      this.ready = false;
      const leaseGen = this.nextLeaseGeneration();

      // Intercept outbound HTTP to r2.vazy.internal BEFORE container.start()
      // so R2 credentials never enter the Go container environment.
      const gateway = this.ctx.exports.R2StateGateway;
      if (!gateway) {
        throw new Error("R2StateGateway export is unavailable");
      }
      await container.interceptOutboundHttp("r2.vazy.internal", gateway);

      const env: Record<string, string> = {
        VAZY_LISTEN_ADDR: "0.0.0.0:8080",
        VAZY_DATA_DIR: "/data",
        VAZY_TRUST_CF_HEADERS: "true",
        VAZY_REQUIRE_TURNSTILE: "true",
        VAZY_REQUIRE_SETUP_CODE: "true",
        VAZY_R2_SYNC_URL: `http://r2.vazy.internal/${SNAPSHOT_KEY}?gen=${leaseGen}`,
        VAZY_R2_BLOBS_URL: "http://r2.vazy.internal/blobs",
        VAZY_MASTER_KEY: this.env.VAZY_MASTER_KEY,
        TURNSTILE_SECRET: this.env.TURNSTILE_SECRET,
        TURNSTILE_SITE_KEY: this.env.TURNSTILE_SITE_KEY,
        VAZY_TURNSTILE_HOSTNAMES: this.env.VAZY_TURNSTILE_HOSTNAMES,
        VAZY_TZ: this.env.VAZY_TZ || "Asia/Ho_Chi_Minh",
        VAZY_ALLOW_MIC_RECORDING:
          this.env.VAZY_ALLOW_MIC_RECORDING === "true" ? "true" : "false",
      };
      if (this.env.VAZY_ALLOWED_ORIGINS) {
        env["VAZY_ALLOWED_ORIGINS"] = this.env.VAZY_ALLOWED_ORIGINS;
      }
      if (this.env.VAZY_PUBLIC_BASE_URL) {
        env["VAZY_PUBLIC_BASE_URL"] = this.env.VAZY_PUBLIC_BASE_URL;
      }
      if (this.env.VAZY_AI_GATEWAY_URL) {
        env["VAZY_AI_GATEWAY_URL"] = this.env.VAZY_AI_GATEWAY_URL;
      }

      container.start({
        enableInternet: true,
        env,
      });
      this.started = true;

      // Schedule keep-alive alarm immediately after container.start() so slow cold restores
      // still retain 24/7 Zalo WebSocket keep-alive supervision.
      const existingAlarm = await this.ctx.storage.getAlarm();
      if (existingAlarm === null) {
        await this.ctx.storage.setAlarm(Date.now() + KEEPALIVE_INTERVAL_MS);
      }

      this.attachContainerMonitor(container);
    } else if (!this.started) {
      // DO isolate woke while the container was already running; re-attach monitor only.
      this.started = true;
      this.attachContainerMonitor(container);
    }

    if (!this.ready) {
      await waitForContainerReady(container.getTcpPort(8080), CONTAINER_READY_TIMEOUT_MS);
      this.ready = true;
    }

    await container.setInactivityTimeout(INACTIVITY_TIMEOUT_MS);
    this.lastActivityTouchMs = Date.now();
    const existingAlarm = await this.ctx.storage.getAlarm();
    if (existingAlarm === null) {
      await this.ctx.storage.setAlarm(Date.now() + KEEPALIVE_INTERVAL_MS);
    }
    return container;
  }

  private attachContainerMonitor(
    container: NonNullable<typeof this.ctx.container>,
  ): void {
    this.ctx.waitUntil(
      container.monitor().then(
        () => {
          this.started = false;
          this.ready = false;
        },
        (err: unknown) => {
          console.error("Vazy container exited with error:", err);
          this.started = false;
          this.ready = false;
        },
      ),
    );
  }

  override async alarm(): Promise<void> {
    try {
      const container = await this.ensureContainerRunning();
      await container.setInactivityTimeout(INACTIVITY_TIMEOUT_MS);
      const res = await container.getTcpPort(8080).fetch("http://vazy.internal/healthz");
      await res.body?.cancel();
      if (!res.ok) {
        console.error("Vazy container /healthz returned non-OK status:", res.status);
        this.ready = false;
      }
    } catch (err: unknown) {
      console.error("VazyRuntimeDO keep-alive alarm failed:", err);
      this.ready = false;
    } finally {
      await this.ctx.storage.setAlarm(Date.now() + KEEPALIVE_INTERVAL_MS);
    }
  }

  override async fetch(request: Request): Promise<Response> {
    const container = await this.ensureContainerRunning();
    const url = new URL(request.url);
    const headers = new Headers(request.headers);
    headers.set("X-Forwarded-Proto", url.protocol === "https:" ? "https" : "http");
    headers.set("X-Forwarded-Host", url.host);
    const forwarded = new Request(request, { headers });
    return container.getTcpPort(8080).fetch(forwarded);
  }
}

export default {
  async fetch(request: Request, env: Cloudflare.Env): Promise<Response> {
    const url = new URL(request.url);
    if (
      url.pathname.startsWith("/api/") ||
      url.pathname.startsWith("/webhooks/") ||
      url.pathname === "/healthz"
    ) {
      const id = env.VAZY_RUNTIME.idFromName("singleton");
      const stub = env.VAZY_RUNTIME.get(id);
      return stub.fetch(request);
    }
    const assetResponse = await env.ASSETS.fetch(request);
    return withSecurityHeaders(url, assetResponse, env);
  },
} satisfies ExportedHandler<Cloudflare.Env>;
