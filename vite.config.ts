import { existsSync, readdirSync, statSync, unlinkSync } from "node:fs";
import { join, resolve } from "node:path";
import { cloudflare, type CloudflareConfig } from "@cloudflare/vite-plugin";
import { defineConfig, type Plugin } from "vite";
import { createEdgeWorkerConfig } from "./cloudflare/shared-config.ts";

function stripPrecompressedSidecars(dir: string): void {
  if (!existsSync(dir)) return;
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) {
      stripPrecompressedSidecars(full);
    } else if (st.isFile() && (entry.endsWith(".br") || entry.endsWith(".gz"))) {
      unlinkSync(full);
    }
  }
}

function stripContainersForWorkerOnlyBuild(
  loadedConfig: CloudflareConfig,
): CloudflareConfig {
  const { containers: _omitContainers, ...restConfig } = loadedConfig;
  const workerExports = loadedConfig.worker.exports
    ? Object.fromEntries(
        Object.entries(loadedConfig.worker.exports).map(([key, value]) => {
          if (value && typeof value === "object" && "container" in value) {
            const { container: _omit, ...restExport } = value as Record<string, unknown>;
            return [key, restExport];
          }
          return [key, value];
        }),
      )
    : undefined;
  return {
    ...restConfig,
    worker: {
      ...loadedConfig.worker,
      ...(workerExports ? { exports: workerExports as typeof loadedConfig.worker.exports } : {}),
    },
  };
}

// Go's embed.FS relies on precompressed .br/.gz sidecars in web/dist,
// whereas Cloudflare Static Assets compresses on the fly and would upload sidecars redundantly.
function stripCloudflarePrecompressedAssets(): Plugin {
  return {
    name: "vazy-strip-cf-precompressed-assets",
    apply: "build",
    closeBundle() {
      if (this.environment?.name !== "client") {
        return;
      }
      const outDir = resolve(
        this.environment.config.root,
        this.environment.config.build.outDir,
      );
      stripPrecompressedSidecars(outDir);
    },
  };
}

export default defineConfig(({ mode }) => ({
  plugins: [
    cloudflare(
      mode === "edge"
        ? {
            containers: false,
            config: (loadedConfig) =>
              createEdgeWorkerConfig(
                loadedConfig,
                resolve(import.meta.dirname, "cloudflare/edge-worker.ts"),
              ),
          }
        : process.env["VAZY_CF_SKIP_CONTAINERS"] === "true"
          ? {
              containers: false,
              config: (loadedConfig) =>
                stripContainersForWorkerOnlyBuild(loadedConfig),
            }
          : undefined,
    ),
    stripCloudflarePrecompressedAssets(),
  ],
  publicDir: "./web/dist",
  build: {
    emptyOutDir: true,
  },
}));
