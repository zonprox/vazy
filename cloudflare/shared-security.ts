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

export function hasNonCanonicalRequestPath(rawUrl: string): boolean {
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

export function isBackendOriginPath(pathname: string): boolean {
  return (
    pathname === "/api" ||
    pathname.startsWith("/api/") ||
    pathname === "/webhooks" ||
    pathname.startsWith("/webhooks/") ||
    pathname === "/healthz" ||
    pathname.startsWith("/healthz/")
  );
}

export function isMissingStaticAssetPath(pathname: string): boolean {
  return pathname.startsWith("/assets/") || FILE_EXTENSION_RE.test(pathname);
}

export function buildSpaCsp(url: URL): string {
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

export function isAllowMicRecording(raw: string | undefined): boolean {
  const norm = (raw ?? "").trim().toLowerCase();
  return norm === "true" || norm === "1";
}

export function buildErrorSecurityHeaders(url: URL, existing?: HeadersInit): Headers {
  const headers = new Headers(existing);
  for (const [key, value] of Object.entries(API_SECURITY_HEADERS)) {
    headers.set(key, value);
  }
  if (url.protocol === "https:") {
    headers.set(
      "Strict-Transport-Security",
      "max-age=31536000; includeSubDomains; preload",
    );
  }
  return headers;
}

export function withErrorSecurityHeaders(url: URL, response: Response): Response {
  const headers = buildErrorSecurityHeaders(url, response.headers);
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

export function withSpaSecurityHeaders(
  url: URL,
  response: Response,
  allowMicRecordingRaw: string | undefined,
): Response {
  const headers = new Headers(response.headers);
  const allowMicRecording = isAllowMicRecording(allowMicRecordingRaw);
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
  headers.set("Cache-Control", response.ok ? "no-cache" : "no-store");
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}
