interface EdgeWorkerEnv {
  ASSETS: Fetcher;
  VAZY_ALLOW_MIC_RECORDING?: string;
}

const API_SECURITY_HEADERS: Record<string, string> = {
  "Cache-Control": "no-store",
  "Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
  "Cross-Origin-Opener-Policy": "same-origin",
  "Cross-Origin-Resource-Policy": "same-origin",
  "Permissions-Policy": "camera=(), geolocation=(), microphone=()",
  "Referrer-Policy": "strict-origin-when-cross-origin",
  "Vary": "Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site, Origin",
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
};

const FILE_EXTENSION_RE = /\/[^/]+\.[a-z0-9]{1,16}$/i;

function hasNonCanonicalPrefix(rawUrl: string): boolean {
  const pathPart = rawUrl.split("?")[0] ?? rawUrl;
  const protoIdx = pathPart.indexOf("://");
  const slashIdx = protoIdx >= 0 ? pathPart.indexOf("/", protoIdx + 3) : 0;
  const afterHost = slashIdx >= 0 ? pathPart.slice(slashIdx) : "";
  return (
    afterHost.includes("//") ||
    afterHost.includes("\\") ||
    afterHost.includes("\0") ||
    /%(?:2f|5c|00|2e)/i.test(afterHost)
  );
}

function isOriginPath(pathname: string): boolean {
  return (
    pathname === "/api" ||
    pathname.startsWith("/api/") ||
    pathname === "/webhooks" ||
    pathname.startsWith("/webhooks/") ||
    pathname === "/healthz" ||
    pathname.startsWith("/healthz/")
  );
}

function isMissingStaticAssetPath(pathname: string): boolean {
  return pathname.startsWith("/assets/") || FILE_EXTENSION_RE.test(pathname);
}

function buildSpaCsp(url: URL): string {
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

function buildErrorHeaders(url: URL): Headers {
  const headers = new Headers(API_SECURITY_HEADERS);
  if (url.protocol === "https:") {
    headers.set(
      "Strict-Transport-Security",
      "max-age=31536000; includeSubDomains; preload",
    );
  }
  return headers;
}

function isAllowMicRecording(raw: string | undefined): boolean {
  const norm = (raw ?? "").trim().toLowerCase();
  return norm === "true" || norm === "1";
}

function withSpaHeaders(url: URL, response: Response, env: EdgeWorkerEnv): Response {
  const headers = new Headers(response.headers);
  const allowMicRecording = isAllowMicRecording(env.VAZY_ALLOW_MIC_RECORDING);
  headers.set("Content-Security-Policy", buildSpaCsp(url));
  if (url.protocol === "https:") {
    headers.set(
      "Strict-Transport-Security",
      "max-age=31536000; includeSubDomains; preload",
    );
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
  headers.set("Cache-Control", "no-cache");
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

export default {
  async fetch(request: Request, env: EdgeWorkerEnv): Promise<Response> {
    const url = new URL(request.url);
    const errorHeaders = buildErrorHeaders(url);

    if (hasNonCanonicalPrefix(request.url)) {
      return new Response("Bad Request", { status: 400, headers: errorHeaders });
    }

    if (isOriginPath(url.pathname)) {
      errorHeaders.set("Content-Type", "application/json; charset=utf-8");
      return new Response(
        JSON.stringify({
          error: {
            code: "origin_route_unconfigured",
            message:
              "Configure script:null bypass routes for /api/*, /webhooks/*, and /healthz to reach the Vazy backend origin.",
          },
        }),
        { status: 502, headers: errorHeaders },
      );
    }

    // Never serve SPA HTML (or cache it as immutable) for missing hashed chunks or file assets.
    if (isMissingStaticAssetPath(url.pathname)) {
      return new Response("Not Found", { status: 404, headers: errorHeaders });
    }

    if (request.method !== "GET" && request.method !== "HEAD") {
      errorHeaders.set("Allow", "GET, HEAD");
      return new Response("Method Not Allowed", { status: 405, headers: errorHeaders });
    }

    const spaRequest = new Request(new URL("/index.html", url), {
      method: request.method,
      headers: request.headers,
    });
    const spaResponse = await env.ASSETS.fetch(spaRequest);
    if (!spaResponse.ok) {
      await spaResponse.body?.cancel();
      return new Response("Not Found", { status: 404, headers: errorHeaders });
    }
    return withSpaHeaders(url, spaResponse, env);
  },
} satisfies ExportedHandler<EdgeWorkerEnv>;
