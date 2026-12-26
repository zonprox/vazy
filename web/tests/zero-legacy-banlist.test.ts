import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";

const WEB_ROOT = resolve(import.meta.dirname, "..");
const REPO_ROOT = resolve(WEB_ROOT, "..");

function walkFiles(dir: string, exts?: Set<string>): string[] {
  if (!existsSync(dir)) return [];
  const entries = readdirSync(dir);
  const out: string[] = [];
  for (const entry of entries) {
    if (entry === "node_modules" || entry === ".git" || entry === "test-results") continue;
    const full = join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) {
      out.push(...walkFiles(full, exts));
    } else if (st.isFile()) {
      if (!exts || exts.has(entry.slice(entry.lastIndexOf(".")))) {
        out.push(full);
      }
    }
  }
  return out.sort();
}

function sha256(path: string): string {
  return createHash("sha256").update(readFileSync(path)).digest("hex");
}

describe("Vazy Zero-Legacy Ban List & Hardened Web Standards", () => {
  const sourceFiles = [
    resolve(WEB_ROOT, "index.html"),
    ...walkFiles(resolve(WEB_ROOT, "src"), new Set([".ts", ".tsx", ".css", ".html"])),
  ];

  it("contains zero banned legacy React/shadcn/CSS/TS/CSP patterns in web/src and web/index.html", () => {
    const violations: string[] = [];
    const rules: Array<{ name: string; pattern: RegExp }> = [
      { name: "Radix asChild", pattern: /\basChild\b/ },
      { name: '"use client" directive', pattern: /["']use client["']/ },
      { name: "React.forwardRef", pattern: /\bforwardRef\b/ },
      { name: "tailwind.config reference", pattern: /tailwind\.config/ },
      { name: "Raw hex color literal", pattern: /(?<!&)#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/ },
      { name: "Raw rgb/rgba/hsl/hsla literal", pattern: /(?<![A-Za-z0-9-])(?:rgba?|hsla?)\s*\(/ },
      { name: "Legacy space-x-*/space-y-* utility", pattern: /(?<!-)\bspace-[xy]-/ },
      { name: "100vw viewport unit", pattern: /\b100vw\b/ },
      { name: "color-mix(in oklch", pattern: /color-mix\(\s*in\s+oklch\b/ },
      { name: "sonner import/reference", pattern: /\bsonner\b/ },
      { name: "dangerouslySetInnerHTML", pattern: /\bdangerouslySetInnerHTML\b/ },
      { name: "innerHTML / outerHTML", pattern: /\.(?:inner|outer)HTML\b/ },
      { name: "Trusted Types createHTML", pattern: /\bcreateHTML\b/ },
      { name: "TypeScript enum", pattern: /(?:^|\s)(?:export\s+)?(?:const\s+)?enum\s+\w+/ },
      { name: "TypeScript namespace", pattern: /(?:^|\s)(?:export\s+)?namespace\s+\w+/ },
      { name: "External Google Fonts CDN", pattern: /fonts\.(?:googleapis|gstatic)\.com/ },
      { name: "dist-registry exposure", pattern: /dist-registry/ },
      { name: "unsafe-inline / unsafe-eval", pattern: /unsafe-inline|unsafe-eval/ },
      {
        name: "Raw Tailwind palette color utility",
        pattern:
          /\b(?:bg|text|border|ring|fill|stroke)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose|white|black)(?:-\d{2,3})?(?:\/\d+)?\b/,
      },
      { name: "Radix SelectValue placeholder prop", pattern: /<SelectValue\b[^>]*\bplaceholder=/ },
      { name: "Radix ToggleGroup type prop", pattern: /<ToggleGroup\b[^>]*\btype=/ },
      { name: "Radix Accordion type prop", pattern: /<Accordion\b[^>]*\btype=/ },
      { name: "Dead Radix data-[state=delayed-open] selector", pattern: /data-\[state=delayed-open\]/ },
      { name: "Unscoped transition-all utility", pattern: /\btransition-all\b/ },
      { name: "Inline style prop (violates strict style-src 'self' CSP)", pattern: /\bstyle=\s*\{/ },
      { name: "Raw <hr> element (use shadcn <Separator />)", pattern: /<hr\b/ },
      {
        name: "Equal width/height utility (prefer size-*)",
        pattern: /\b(?:w-(\d+(?:\.\d+)?)\s+h-\1|h-(\d+(?:\.\d+)?)\s+w-\2)\b/,
      },
      {
        name: "Conflicting flex-col on <Item> without flex-nowrap",
        pattern: /<Item\b[^>]*\bflex-col\b(?![^>]*\bflex-nowrap\b)[^>]*>/,
      },
      {
        name: "Template literal interpolation in className (use cn())",
        pattern: /\bclassName=\{`[^`]*\$\{/,
      },
      {
        name: "Manual truncate trio (prefer truncate shorthand)",
        pattern: /\boverflow-hidden\s+text-ellipsis\s+whitespace-nowrap\b/,
      },
      {
        name: "Radix SelectContent position=popper (Base UI uses alignItemWithTrigger)",
        pattern: /<SelectContent\b[^>]*\bposition=["']popper["']/,
      },
      {
        name: "Legacy Tailwind v3 arbitrary ring-[3px] (use Tailwind v4 ring-3)",
        pattern: /\bring-\[3px\]/,
      },
      {
        name: "Non-standard focus ring opacity ring-ring/50 (use Muoi ring-ring/30)",
        pattern: /\bring-ring\/50\b/,
      },
    ];

    for (const file of sourceFiles) {
      const lines = readFileSync(file, "utf8").split("\n");
      const rel = relative(REPO_ROOT, file);
      for (let i = 0; i < lines.length; i += 1) {
        const line = lines[i] ?? "";
        for (const rule of rules) {
          if (rule.pattern.test(line)) {
            violations.push(`${rel}:${i + 1} [${rule.name}] ${line.trim()}`);
          }
        }
      }
    }

    assert.deepEqual(violations, [], `Zero-Legacy Ban List violations:\n${violations.join("\n")}`);
  });

  it("never uses sub-12px font sizes in web/src (DESIGN.md >= 12px floor)", () => {
    const violations: string[] = [];
    for (const file of sourceFiles) {
      const lines = readFileSync(file, "utf8").split("\n");
      const rel = relative(REPO_ROOT, file);
      for (let i = 0; i < lines.length; i += 1) {
        const line = lines[i] ?? "";
        for (const m of line.matchAll(/text-\[(\d+(?:\.\d+)?)(px|rem)\]/g)) {
          const val = Number(m[1]);
          const px = m[2] === "rem" ? val * 16 : val;
          if (px < 12) {
            violations.push(`${rel}:${i + 1} uses ${m[0]} (${px}px < 12px)`);
          }
        }
      }
    }
    assert.deepEqual(violations, [], `Sub-12px font size violations:\n${violations.join("\n")}`);
  });

  it("enforces Two-Layer Material Model, canonical clipboard, typed toasts, CodeBlock, and Item variant invariants", () => {
    const violations: string[] = [];

    for (const file of sourceFiles) {
      if (!file.endsWith(".tsx") && !file.endsWith(".ts")) continue;
      const content = readFileSync(file, "utf8");
      const rel = relative(REPO_ROOT, file);
      const isUiPrimitive = rel.startsWith("web/src/components/ui/");

      // 1. No backdrop-blur outside floating functional overlays (ui primitives & [data-floating-chrome])
      if (!isUiPrimitive) {
        const lines = content.split("\n");
        for (let i = 0; i < lines.length; i += 1) {
          const line = lines[i] ?? "";
          if (/\bbackdrop-blur\b/.test(line)) {
            const window = lines.slice(Math.max(0, i - 3), i + 2).join(" ");
            if (!window.includes("data-floating-chrome")) {
              violations.push(
                `${rel}:${i + 1} [Content-layer backdrop-blur violates Two-Layer Material Model] ${line.trim()}`,
              );
            }
          }
        }
      }

      // 2. No raw navigator.clipboard outside canonical CopyButton / CodeBlockCopyButton
      if (
        rel !== "web/src/components/copy-button.tsx" &&
        rel !== "web/src/components/ui/code-block.tsx" &&
        content.includes("navigator.clipboard")
      ) {
        violations.push(
          `${rel} [Raw navigator.clipboard — use CopyButton or useCopyToClipboard from @/components/copy-button]`,
        );
      }

      // 3. No raw <code> nested directly inside <CodeBlockContent>
      if (/<CodeBlockContent\b[^>]*>\s*<code\b/.test(content)) {
        violations.push(
          `${rel} [Nested <code> inside <CodeBlockContent> — pass string children directly]`,
        );
      }

      // 4. No <Item> color/surface overrides (use variant="card" | "surface" | "selected")
      if (!isUiPrimitive) {
        for (const m of content.matchAll(/<Item\b([\s\S]{0,300}?)>/g)) {
          const attrs = m[1] ?? "";
          if (/\b(?:bg-card|bg-surface)\b/.test(attrs)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [<Item> surface override in className — use variant="card" or variant="surface"]`,
            );
          }
        }
      }

      // 5. All toast.add({...}) calls must declare an explicit semantic type
      if (!isUiPrimitive) {
        for (const m of content.matchAll(/toast\.add\(\{/g)) {
          const start = m.index + m[0].length;
          let depth = 1;
          let pos = start;
          while (pos < content.length && depth > 0) {
            if (content[pos] === "{") depth += 1;
            else if (content[pos] === "}") depth -= 1;
            pos += 1;
          }
          const block = content.slice(m.index, pos);
          if (!/\btype\s*:/.test(block)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [toast.add() missing explicit semantic type ("success"|"info"|"warning"|"error")]`,
            );
          }
        }

        // 6. No descendant [&_[data-slot=...]] slot overrides in feature/app code (use proper variants)
        for (const m of content.matchAll(/\[&_\[data-slot=[^\]]+\]\]/g)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Descendant data-slot override ${m[0]} — promote a proper variant on the UI primitive instead]`,
          );
        }

        // 7. No DropdownMenuSeparator / ContextMenuSeparator nested directly inside *MenuGroup
        for (const [groupTag, sepTag] of [
          ["DropdownMenuGroup", "DropdownMenuSeparator"],
          ["ContextMenuGroup", "ContextMenuSeparator"],
        ] as const) {
          const groupRe = new RegExp(`<${groupTag}\\b[^>]*>([\\s\\S]*?)<\\/${groupTag}>`, "g");
          for (const m of content.matchAll(groupRe)) {
            if (m[1]?.includes(`<${sepTag}`)) {
              const line = content.slice(0, m.index).split("\n").length;
              violations.push(
                `${rel}:${line} [<${sepTag} /> must sit between <${groupTag}> blocks, not inside one]`,
              );
            }
          }
        }

        // 8. Canonical cn import from "cn" (never "@/lib/utils")
        if (/\bfrom\s+["']@\/lib\/utils["']/.test(content)) {
          violations.push(`${rel} [Import cn directly from "cn", not "@/lib/utils"]`);
        }
      }
    }

    assert.deepEqual(violations, [], `Shadcn & Muoi invariant violations:\n${violations.join("\n")}`);
  });

  it("does not expose dist-registry under web/public", () => {
    const publicRegistry = resolve(WEB_ROOT, "public/dist-registry");
    const publicR = resolve(WEB_ROOT, "public/r");
    assert.equal(existsSync(publicRegistry), false, "web/public/dist-registry must not exist");
    assert.equal(existsSync(publicR), false, "web/public/r must not exist");
  });
});

describe("Bundle Parity, Pre-Compression & Self-Hosted Vietnamese Fonts", () => {
  const webDist = resolve(WEB_ROOT, "dist");
  const goDist = resolve(REPO_ROOT, "internal/server/webdist");

  it("web/dist and internal/server/webdist have identical files and SHA-256 checksums", () => {
    const webFiles = walkFiles(webDist)
      .map((f) => relative(webDist, f))
      .filter((f) => f !== ".gitkeep");
    const goFiles = walkFiles(goDist)
      .map((f) => relative(goDist, f))
      .filter((f) => f !== ".gitkeep");

    assert.deepEqual(goFiles, webFiles, "File sets in web/dist and internal/server/webdist must match");
    for (const rel of webFiles) {
      assert.equal(
        sha256(join(goDist, rel)),
        sha256(join(webDist, rel)),
        `Checksum mismatch for ${rel}`,
      );
    }
  });

  it("emits .br and .gz assets for compressible files >= 256B and self-hosts Latin + Vietnamese WOFF2 fonts", () => {
    const webFiles = walkFiles(webDist).map((f) => relative(webDist, f));
    const fileSet = new Set(webFiles);

    for (const rel of webFiles) {
      if (!rel.endsWith(".js") && !rel.endsWith(".css") && !rel.endsWith(".html")) continue;
      const rawSize = statSync(join(webDist, rel)).size;
      if (rawSize >= 256) {
        assert.ok(fileSet.has(`${rel}.br`), `Missing Brotli asset ${rel}.br`);
        assert.ok(fileSet.has(`${rel}.gz`), `Missing Gzip asset ${rel}.gz`);
      }
    }

    assert.ok(
      webFiles.some((f) => f.includes("inter-vietnamese") && f.endsWith(".woff2")),
      "Self-hosted Inter Variable Vietnamese WOFF2 subset must be present",
    );
    assert.ok(
      webFiles.some((f) => f.includes("geist-mono-vietnamese") && f.endsWith(".woff2")),
      "Self-hosted Geist Mono Variable Vietnamese WOFF2 subset must be present",
    );
  });
});

describe("Cloudflare & Container Boundary Invariants (SPEC.md §10)", () => {
  it("contains zero Wrangler config files anywhere in the repository", () => {
    const allFiles = walkFiles(REPO_ROOT);
    const wrangler = allFiles.filter((f) => /wrangler\.(toml|jsonc?)$/i.test(f));
    assert.deepEqual(wrangler, [], `Wrangler files are forbidden: ${wrangler.join(", ")}`);
  });

  it("enforces Cloudflare cf config, interceptOutboundHttp host-only, and container security invariants", () => {
    const cfConfig = readFileSync(resolve(REPO_ROOT, "cloudflare.config.ts"), "utf8");
    const cfWorker = readFileSync(resolve(REPO_ROOT, "cloudflare/worker.ts"), "utf8");
    const dockerfile = readFileSync(resolve(REPO_ROOT, "Dockerfile"), "utf8");
    const compose = readFileSync(resolve(REPO_ROOT, "compose.yaml"), "utf8");

    assert.match(cfConfig, /maxInstances:\s*1\b/);
    assert.match(cfWorker, /interceptOutboundHttp\(\s*["']r2\.vazy\.internal["']/);
    assert.equal(/interceptOutboundHttp\(\s*["']https?:\/\//.test(cfWorker), false);

    assert.match(dockerfile, /CGO_ENABLED=0/);
    assert.match(dockerfile, /gcr\.io\/distroless\/static-debian13:nonroot/);
    assert.match(dockerfile, /65532:65532/);
    assert.match(dockerfile, /\/vazy.*healthcheck/);

    assert.equal(/^version\s*:/m.test(compose), false, "compose.yaml must not have legacy version: key");
    assert.match(compose, /read_only:\s*true/);
    assert.match(compose, /cap_drop:\s*\n\s*-\s*ALL/);
    assert.match(compose, /no-new-privileges:true/);
    assert.match(compose, /127\.0\.0\.1:\$\{VAZY_PORT:-8080\}:8080/);
  });
});
