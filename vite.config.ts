import { resolve } from "node:path";
import { cloudflare } from "@cloudflare/vite-plugin";
import { defineConfig } from "vite";

export default defineConfig(({ mode }) => ({
  plugins: [
    cloudflare(
      mode === "edge"
        ? {
            containers: false,
            config: () => ({
              worker: {
                name: "vazy-web",
                compatibilityDate: "2026-12-01",
                entrypoint: resolve(import.meta.dirname, "cloudflare/edge-worker.ts"),
                workersDev: false,
                assets: {
                  notFoundHandling: "single-page-application",
                  runWorkerFirst: ["/api/*", "/webhooks/*", "/healthz"],
                },
              },
            }),
          }
        : undefined,
    ),
  ],
  publicDir: "./web/dist",
  build: {
    emptyOutDir: true,
  },
}));
