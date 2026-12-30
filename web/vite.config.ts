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

function preloadCriticalFont(): Plugin {
  return {
    name: "vazy-preload-critical-font",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler(html, ctx) {
        if (!ctx.bundle) return html;
        const primaryFont = Object.keys(ctx.bundle).find(
          (fileName) =>
            fileName.includes("inter-latin-wght-normal") && fileName.endsWith(".woff2"),
        );
        if (!primaryFont) return html;
        return [
          {
            tag: "link",
            attrs: {
              rel: "preload",
              href: `/${primaryFont}`,
              as: "font",
              type: "font/woff2",
              crossorigin: "",
            },
            injectTo: "head",
          },
        ];
      },
    },
  };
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
  plugins: [react(), tailwindcss(), preloadCriticalFont(), precompressAssets()],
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
        // Modern Vite 8 / Rolldown 1.6 codeSplitting (replaces deprecated manualChunks).
        // Keeps initial auth/boot chunks lean while collapsing sub-2 KB shared Base UI and UI
        // primitive micro-chunks into stable, long-term cached workspace chunks.
        codeSplitting: {
          minSize: 15_000,
          groups: [
            {
              name: "vendor-react",
              test: /node_modules[\\/](?:react|react-dom|scheduler)[\\/]/,
              priority: 45,
            },
            {
              name: "vendor-calendar",
              test: /node_modules[\\/](?:react-day-picker|date-fns)[\\/]/,
              priority: 42,
            },
            {
              name: "vendor-cmdk",
              test: /node_modules[\\/]cmdk[\\/]/,
              priority: 41,
            },
            {
              name: "vendor-baseui-core",
              test: /node_modules[\\/](?:@base-ui[\\/]utils|@base-ui[\\/]react[\\/](?:utils|csp-provider|direction-provider|toast|button|use-render|merge-props|types)[\\/])/,
              priority: 35,
            },
            {
              name: "vendor-baseui-workspace",
              test: /node_modules[\\/](?:@floating-ui|@base-ui[\\/]react[\\/])/,
              minShareCount: 2,
              priority: 25,
            },
            {
              name: "vendor-icons",
              test: /node_modules[\\/]lucide-react[\\/]/,
              minShareCount: 2,
              priority: 20,
            },
            {
              name: "app-core",
              test: /src[\\/](?:lib[\\/](?:api|workspace-context|route-loaders|theme)\.tsx?$|i18n[\\/](?:context|formatters)\.tsx?$|components[\\/](?:load-error-alert|ui[\\/](?:alert|button|spinner|toast))\.tsx?$)/,
              priority: 15,
            },
            {
              name: "vendor-chat",
              test: /src[\\/]components[\\/]ui[\\/](?:attachment|bubble|code-block|marker|message|message-scroller|trace)\.tsx$/,
              priority: 14,
            },
            {
              name: "app-ui-workspace",
              test: /src[\\/](?:components|hooks)[\\/]/,
              minShareCount: 2,
              priority: 10,
            },
          ],
        },
      },
    },
  },
  server: {
    port: 5173,
    fs: {
      strict: "extended",
    },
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
