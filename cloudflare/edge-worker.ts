import {
  buildErrorSecurityHeaders,
  hasNonCanonicalRequestPath,
  isBackendOriginPath,
  isMissingStaticAssetPath,
  withSpaSecurityHeaders,
} from "./shared-security.ts";

interface EdgeWorkerEnv {
  ASSETS: Fetcher;
  VAZY_ALLOW_MIC_RECORDING?: string;
}

export default {
  async fetch(request: Request, env: EdgeWorkerEnv): Promise<Response> {
    const url = new URL(request.url);
    const errorHeaders = buildErrorSecurityHeaders(url);

    if (hasNonCanonicalRequestPath(request.url)) {
      return new Response("Bad Request", { status: 400, headers: errorHeaders });
    }

    if (isBackendOriginPath(url.pathname)) {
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
    return withSpaSecurityHeaders(url, spaResponse, env.VAZY_ALLOW_MIC_RECORDING);
  },
} satisfies ExportedHandler<EdgeWorkerEnv>;
