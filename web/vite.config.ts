import { readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { brotliCompressSync, constants, gzipSync } from "node:zlib";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

const COMPRESSIBLE_EXTS = new Set([".html", ".js", ".css", ".svg", ".json", ".txt", ".wasm"]);

function walkFiles(dir: string): string[] {
  const entries = readdirSync(dir);
  const files: string[] = [];
  for (const entry of entries) {
    const full = join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) {
      files.push(...walkFiles(full));
    } else if (st.isFile()) {
      files.push(full);
    }
  }
  return files;
}

function precompressAssets(): Plugin {
  let outDir = "dist";
  return {
    name: "vazy-precompress",
    apply: "build",
    configResolved(config) {
      outDir = resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      for (const filePath of walkFiles(outDir)) {
        const ext = extname(filePath).toLowerCase();
        if (!COMPRESSIBLE_EXTS.has(ext)) {
          continue;
        }
        const raw = readFileSync(filePath);
        if (raw.byteLength < 256) {
          continue;
        }
        const br = brotliCompressSync(raw, {
          params: {
            [constants.BROTLI_PARAM_QUALITY]: 11,
          },
        });
        const gz = gzipSync(raw, { level: 9 });
        writeFileSync(`${filePath}.br`, br);
        writeFileSync(`${filePath}.gz`, gz);
      }
    },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), precompressAssets()],
  resolve: {
    alias: {
      "@": resolve(import.meta.dirname, "src"),
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    cssCodeSplit: true,
    target: "esnext",
    rolldownOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("node_modules/react/") || id.includes("node_modules/react-dom/")) {
            return "vendor-react";
          }
          if (id.includes("node_modules/@base-ui/")) {
            return "vendor-baseui";
          }
          return undefined;
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/api": {
        target: "http://127.0.0.1:8080",
        changeOrigin: true,
        ws: true,
      },
      "/healthz": {
        target: "http://127.0.0.1:8080",
        changeOrigin: true,
      },
    },
  },
});
