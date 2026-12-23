const SECURITY_HEADERS: Record<string, string> = {
  "Cache-Control": "no-store",
  "Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
  "Permissions-Policy": "camera=(), microphone=(), geolocation=()",
  "Referrer-Policy": "strict-origin-when-cross-origin",
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
};

function isOriginPath(pathname: string): boolean {
  return (
    pathname === "/api" ||
    pathname.startsWith("/api/") ||
    pathname === "/webhooks" ||
    pathname.startsWith("/webhooks/") ||
    pathname === "/healthz"
  );
}

export default {
  fetch(request: Request): Response {
    const url = new URL(request.url);
    const headers = new Headers(SECURITY_HEADERS);
    if (isOriginPath(url.pathname)) {
      headers.set("Content-Type", "application/json; charset=utf-8");
      return new Response(
        JSON.stringify({
          error: "origin_route_unconfigured",
          message:
            "Configure script:null bypass routes for /api/*, /webhooks/*, and /healthz to reach the Vazy backend origin.",
        }),
        { status: 502, headers },
      );
    }
    return new Response("Not Found", { status: 404, headers });
  },
} satisfies ExportedHandler;
