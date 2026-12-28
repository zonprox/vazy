import type { CloudflareConfig } from "@cloudflare/vite-plugin";

export const CLOUDFLARE_COMPATIBILITY_DATE = "2026-12-28";

export const CLOUDFLARE_OBSERVABILITY = {
  enabled: true,
  redactQueryString: true,
  logs: {
    enabled: true,
    invocationLogs: true,
    headSamplingRate: 1,
  },
  traces: {
    enabled: true,
    headSamplingRate: 0.1,
  },
};

export const EDGE_ORIGIN_PATHS = [
  "/api",
  "/api/*",
  "/webhooks",
  "/webhooks/*",
  "/healthz",
  "/healthz/*",
];

export const FULLSTACK_WORKER_PATHS = ["/", "/index.html", ...EDGE_ORIGIN_PATHS];

export function createEdgeWorkerConfig(
  loadedConfig: CloudflareConfig,
  entrypoint: string,
): CloudflareConfig {
  const assetsBinding = loadedConfig.worker.env?.["ASSETS"];
  if (!assetsBinding) {
    throw new Error("Expected ASSETS binding in loaded cloudflare.config.ts");
  }
  const allowMicBinding = loadedConfig.worker.env?.["VAZY_ALLOW_MIC_RECORDING"];
  return {
    worker: {
      name: "vazy-web",
      compatibilityDate: CLOUDFLARE_COMPATIBILITY_DATE,
      entrypoint,
      workersDev: false,
      previewUrls: false,
      observability: CLOUDFLARE_OBSERVABILITY,
      assets: {
        notFoundHandling: "none",
        runWorkerFirst: ["/", "/index.html", ...EDGE_ORIGIN_PATHS],
      },
      env: {
        ASSETS: assetsBinding,
        ...(allowMicBinding ? { VAZY_ALLOW_MIC_RECORDING: allowMicBinding } : {}),
      },
    },
  };
}
