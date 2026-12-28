import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { pathToFileURL } from "node:url";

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
      {
        name: "Non-compositor layout transition (avoid animating width/height/left/right/top/bottom/margin/padding)",
        pattern:
          /\btransition-\[[^\]]*\b(?:width|height|left|right|top|bottom|margin|padding)\b[^\]]*\]/,
      },
      {
        name: "Non-canonical Lucide icon alias (use TrashIcon, TriangleAlertIcon, CircleAlertIcon, CircleCheckIcon, ContactRoundIcon, UsersIcon, SlidersHorizontalIcon, Link2Icon)",
        pattern:
          /\b(?:Trash2Icon|AlertTriangleIcon|AlertCircleIcon|CheckCircle2Icon|UserSquare2Icon|UsersRoundIcon|Settings2Icon|LinkIcon)\b/,
      },
      {
        name: "Deprecated Recharts <Cell> import (use Recharts 3.x Bar shape prop with <Rectangle>)",
        pattern: /import\s*\{[^}]*\bCell\b[^}]*\}\s*from\s*["']recharts["']/,
      },
      {
        name: "Deprecated navigator.platform API (use navigator.userAgentData?.platform || navigator.userAgent)",
        pattern: /\bnavigator\.platform\b/,
      },
      {
        name: "React.cloneElement (prefer Base UI render prop or typed JSX)",
        pattern: /\bcloneElement\s*\(/,
      },
      {
        name: "Legacy React <Context.Provider> (React 19 uses <Context value={...}> directly)",
        pattern: /Context\.Provider\b/,
      },
      {
        name: "Legacy Tailwind v3 break-words utility (use Tailwind v4 wrap-break-word)",
        pattern: /\bbreak-words\b/,
      },
      {
        name: "Ad-hoc py-0 override on <Card> (use canonical <Card padding=\"none\">)",
        pattern: /<Card\b[^>]*\bpy-0\b/,
      },
      {
        name: "Ad-hoc p-0 override on <CardContent> (use canonical <CardContent padding=\"none\">)",
        pattern: /<CardContent\b[^>]*\bp-0\b/,
      },
      {
        name: "Ad-hoc static size-* override on <Avatar> (use canonical <Avatar size=\"sm|default|lg|xl|2xl\">)",
        pattern: /<Avatar\b[^>]*className=["'][^"']*(?<![:\-])\bsize-\d+/,
      },
      {
        name: "Ad-hoc radius/shadow override on <Card> (use Card variant prop)",
        pattern: /<Card\b[^>]*className=["'][^"']*\b(?:rounded-|shadow-)/,
      },
      {
        name: "Ad-hoc radius/horizontal-padding override on <Badge> (use Badge built-in variants)",
        pattern: /<Badge\b[^>]*className=["'][^"']*\b(?:rounded-|px-)/,
      },
      {
        name: "Retired OpenAI model ID (use gpt-5.4-mini / gpt-5.5)",
        pattern: /["'](?:openai\/)?gpt-5(?:-mini)?["']/,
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
      const lines = content.split("\n");
      const rel = relative(REPO_ROOT, file);
      const isUiPrimitive = rel.startsWith("web/src/components/ui/");

      // 1. No backdrop-blur outside floating functional overlays (ui primitives & [data-floating-chrome])
      if (!isUiPrimitive) {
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
        // 4b. No <Card> Liquid Glass or popover surface overrides (use <FloatingActionBar> for floating docks)
        for (const m of content.matchAll(/<Card\b([\s\S]{0,300}?)>/g)) {
          const attrs = m[1] ?? "";
          if (/\b(?:bg-popover|backdrop-blur)\b/.test(attrs)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [<Card> floating/glass surface override — use <FloatingActionBar> for floating action chrome]`,
            );
          }
        }
        // 4c. No inline array literals on Base UI <Select items={[...]}> (must memoize for stable identity)
        for (const m of content.matchAll(/<Select\b[\s\S]{0,200}?\bitems=\{\s*\[/g)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Inline array literal in <Select items={[...]}> — memoize items with React.useMemo]`,
          );
        }
        // 4d. No raw <Input type="time"> outside canonical TimeInput component
        if (rel !== "web/src/components/time-input.tsx") {
          for (const m of content.matchAll(/<Input\b[\s\S]{0,200}?\btype=["']time["']/g)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [Raw <Input type="time"> — use canonical <TimeInput /> from @/components/time-input]`,
            );
          }
        }
        // 4e. Every <form> must specify noValidate so shadcn <FieldError> replaces native browser validation tooltips
        for (const m of content.matchAll(/<form\b/g)) {
          let pos = m.index + m[0].length;
          let depth = 0;
          while (pos < content.length) {
            const ch = content[pos];
            if (ch === "{") depth += 1;
            else if (ch === "}") depth -= 1;
            else if (ch === ">" && depth === 0) break;
            pos += 1;
          }
          const formTag = content.slice(m.index, pos + 1);
          if (!/\bnoValidate\b/.test(formTag)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [<form> missing noValidate — use shadcn <FieldError> validation instead of native browser tooltips]`,
            );
          }
        }
      }

      // 4f. Zero native HTML title= tooltip attributes inside UI primitives (use shadcn <Tooltip> or aria-label)
      if (isUiPrimitive) {
        for (let i = 0; i < lines.length; i += 1) {
          const line = lines[i] ?? "";
          if (
            /\btitle=(?:"[^"]*"|\{[^}]*\})/.test(line) &&
            !/title\s*[?:,]/.test(line) &&
            !/resolvedTitle/.test(line)
          ) {
            violations.push(
              `${rel}:${i + 1} [Native HTML title= attribute in UI primitive — use aria-label or shadcn <Tooltip>] ${line.trim()}`,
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

        // 9. No ad-hoc surface/border choice-card overrides on <Field> (use <FieldLabel size="sm"><Field ...>)
        for (const m of content.matchAll(/<Field\b([\s\S]{0,260}?)>/g)) {
          const attrs = m[1] ?? "";
          if (/\brounded-2xl\b/.test(attrs) && /\bbg-surface\b/.test(attrs)) {
            const line = content.slice(0, m.index).split("\n").length;
            violations.push(
              `${rel}:${line} [<Field> ad-hoc choice-card surface override — wrap in canonical <FieldLabel size="sm">]`,
            );
          }
        }

        // 10. Single root <TooltipProvider> in App.tsx (no redundant nested providers)
        if (rel !== "web/src/App.tsx" && /<TooltipProvider\b/.test(content)) {
          violations.push(
            `${rel} [Duplicate <TooltipProvider> — mount once at root in web/src/App.tsx]`,
          );
        }

        // 11. Prefer overflow-clip over overflow-hidden in non-UI feature/component code (DESIGN.md)
        for (let i = 0; i < lines.length; i++) {
          const line = lines[i] ?? "";
          if (/\boverflow-hidden\b/.test(line)) {
            violations.push(
              `${rel}:${i + 1} [Use overflow-clip instead of overflow-hidden for non-scroll clipping] ${line.trim()}`,
            );
          }
        }

        // 11b. No hand-rolled bordered surface/card <div> wrappers directly around <Table>
        for (const m of content.matchAll(
          /<div\b[^>]*className="[^"]*\brounded-(?:xl|2xl|3xl|4xl)\b[^"]*\bborder\b[^"]*\bbg-(?:surface|card)\b[^"]*"[^>]*>\s*<Table\b/g,
        )) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Use canonical <Card variant="surface" padding="none"> instead of a hand-rolled surface <div> around <Table>]`,
          );
        }

        // 12. Items must live inside their Group (*Group / *RadioGroup) in Select, DropdownMenu, ContextMenu
        for (const [containerTag, groupTag, radioGroupTag, itemTag] of [
          ["SelectContent", "SelectGroup", "", "SelectItem"],
          ["DropdownMenuContent", "DropdownMenuGroup", "DropdownMenuRadioGroup", "DropdownMenuItem"],
          ["DropdownMenuSubContent", "DropdownMenuGroup", "DropdownMenuRadioGroup", "DropdownMenuItem"],
          ["ContextMenuContent", "ContextMenuGroup", "ContextMenuRadioGroup", "ContextMenuItem"],
          ["ContextMenuSubContent", "ContextMenuGroup", "ContextMenuRadioGroup", "ContextMenuItem"],
        ] as const) {
          const containerRe = new RegExp(`<${containerTag}\\b[^>]*>([\\s\\S]*?)<\\/${containerTag}>`, "g");
          for (const m of content.matchAll(containerRe)) {
            let body = m[1] ?? "";
            if (containerTag === "DropdownMenuContent") {
              body = body.replace(/<DropdownMenuSubContent\b[^>]*>[\s\S]*?<\/DropdownMenuSubContent>/g, "");
            }
            if (containerTag === "ContextMenuContent") {
              body = body.replace(/<ContextMenuSubContent\b[^>]*>[\s\S]*?<\/ContextMenuSubContent>/g, "");
            }
            body = body.replace(new RegExp(`<${groupTag}\\b[^>]*>[\\s\\S]*?<\\/${groupTag}>`, "g"), "");
            if (radioGroupTag) {
              body = body.replace(
                new RegExp(`<${radioGroupTag}\\b[^>]*>[\\s\\S]*?<\\/${radioGroupTag}>`, "g"),
                "",
              );
            }
            if (body.includes(`<${itemTag}`)) {
              const line = content.slice(0, m.index).split("\n").length;
              violations.push(
                `${rel}:${line} [<${itemTag}> inside <${containerTag}> must be wrapped in <${groupTag}>]`,
              );
            }
          }
        }

        // 13. Leaf <Field> blocks containing a disabled control must set data-disabled (forms.md)
        const fieldOpenRe = /<Field(?=\s|>)/g;
        for (const fm of content.matchAll(fieldOpenRe)) {
          const start = fm.index;
          const gt = content.indexOf(">", start);
          if (gt === -1 || content[gt - 1] === "/") continue;
          const openTag = content.slice(start, gt + 1);
          let depth = 1;
          let cur = gt + 1;
          while (depth > 0 && cur < content.length) {
            const sub = content.slice(cur);
            const nm = /<(\/?)Field(?=\s|>|\/)/.exec(sub);
            if (!nm) break;
            if (nm[1] === "/") {
              depth -= 1;
              if (depth === 0) {
                const body = content.slice(gt + 1, cur + nm.index);
                if (!/<Field(?=\s|>)/.test(body)) {
                  const hasDisabledControl =
                    /<(?:Input|Textarea|Select|Switch|Checkbox|Slider|RadioGroup|InputGroupInput|InputGroupTextarea|PasswordInput|DatePicker|DateTimePicker|SearchableCombobox|ToggleGroup|InputOTP)\b[\s\S]{0,400}?\bdisabled\b/.test(
                      body,
                    );
                  if (hasDisabledControl && !openTag.includes("data-disabled")) {
                    const line = content.slice(0, start).split("\n").length;
                    violations.push(
                      `${rel}:${line} [<Field> wraps a disabled control without data-disabled]`,
                    );
                  }
                }
                break;
              }
            } else {
              const ngt = content.indexOf(">", cur + nm.index);
              if (ngt !== -1 && content[ngt - 1] !== "/") {
                depth += 1;
              }
            }
            cur += nm.index + nm[0].length;
          }
        }
        // 13b. Zero raw native HTML interactive/form/table/callout controls outside ui/ primitives
        const nativeControlRe =
          /<(button|input|select|textarea|table|thead|tbody|tfoot|tr|th|td|label|fieldset|legend|dialog|details|summary|progress|meter|pre|kbd)(?=[\s/>])/;
        for (let i = 0; i < lines.length; i++) {
          const line = lines[i] ?? "";
          const trimmed = line.trim();
          if (trimmed.startsWith("//") || trimmed.startsWith("*") || trimmed.startsWith("/*")) {
            continue;
          }
          const nm = nativeControlRe.exec(line);
          if (nm) {
            violations.push(
              `${rel}:${i + 1} [Raw native <${nm[1]}> in non-UI code — use canonical shadcn primitive (Button/ItemButton/BreadcrumbButton/FileInput/Input/Select/Textarea/Table/Field/Dialog/Progress/CodeBlock/Kbd)] ${trimmed}`,
            );
          }
        }

        // 13c. Use canonical useMenuDialogFocusHandoff() instead of ad-hoc suppress*FinalFocusRef refs
        if (/\bsuppress(?:Menu|Context)FinalFocusRef\b/.test(content)) {
          violations.push(
            `${rel} [Ad-hoc suppress*FinalFocusRef — use canonical useMenuDialogFocusHandoff() hook]`,
          );
        }
      }

      // 14. Prefer dvh over svh and logical directional utilities across all of web/src (including ui/)
      for (let i = 0; i < lines.length; i++) {
        const line = lines[i] ?? "";
        if (/\b(?:min-h|max-h|h)-(?:svh|\[[^\]]*svh[^\]]*\])/.test(line)) {
          violations.push(
            `${rel}:${i + 1} [Use dvh viewport units instead of svh] ${line.trim()}`,
          );
        }
        if (/\b(?:ml-|mr-|pl-|pr-|text-left|text-right)\b/.test(line)) {
          violations.push(
            `${rel}:${i + 1} [Use logical directional utilities (ms-/me-/ps-/pe-/text-start/text-end)] ${line.trim()}`,
          );
        }
      }
    }

    // 15. UI primitive structural invariants (KbdGroup phrasing HTML, title font/SVG parity, button defaults, Base UI 1.10 data-instant, built-in IME guard)
    const kbdSrc = readFileSync(resolve(WEB_ROOT, "src/components/ui/kbd.tsx"), "utf8");
    if (!/<kbd\s+data-slot="kbd-group"/.test(kbdSrc)) {
      violations.push(
        "web/src/components/ui/kbd.tsx [KbdGroup must render <kbd data-slot=\"kbd-group\"> (valid phrasing HTML inside <Button>)]",
      );
    }
    for (const [uiFile, titleSlot] of [
      ["src/components/ui/card.tsx", "card-title"],
      ["src/components/ui/dialog.tsx", "dialog-title"],
      ["src/components/ui/drawer.tsx", "drawer-title"],
      ["src/components/ui/sheet.tsx", "sheet-title"],
      ["src/components/ui/alert-dialog.tsx", "alert-dialog-title"],
      ["src/components/ui/popover.tsx", "popover-title"],
    ] as const) {
      const uiSrc = readFileSync(resolve(WEB_ROOT, uiFile), "utf8");
      if (!uiSrc.includes("font-heading") || !uiSrc.includes("[&_svg:not([class*='size-'])]:size-4")) {
        violations.push(
          `web/${uiFile} [${titleSlot} must standardize font-heading and [&_svg:not([class*='size-'])]:size-4]`,
        );
      }
    }
    for (const uiFile of [
      "src/components/ui/attachment.tsx",
      "src/components/ui/carousel.tsx",
      "src/components/ui/item.tsx",
      "src/components/ui/breadcrumb.tsx",
    ] as const) {
      const uiSrc = readFileSync(resolve(WEB_ROOT, uiFile), "utf8");
      if (!uiSrc.includes('type = "button"')) {
        violations.push(
          `web/${uiFile} [UI action button helpers must default type = "button" to avoid unintended form submission]`,
        );
      }
    }
    for (const uiFile of [
      "src/components/ui/dropdown-menu.tsx",
      "src/components/ui/context-menu.tsx",
      "src/components/ui/select.tsx",
      "src/components/ui/combobox.tsx",
      "src/components/ui/popover.tsx",
      "src/components/ui/tooltip.tsx",
      "src/components/ui/hover-card.tsx",
      "src/components/ui/dialog.tsx",
      "src/components/ui/alert-dialog.tsx",
    ] as const) {
      const uiSrc = readFileSync(resolve(WEB_ROOT, uiFile), "utf8");
      if (!uiSrc.includes("data-instant:animate-none")) {
        violations.push(
          `web/${uiFile} [Popup primitive must include Base UI 1.10 data-instant:animate-none guard]`,
        );
      }
    }
    for (const uiFile of [
      "src/components/ui/sheet.tsx",
      "src/components/ui/drawer.tsx",
    ] as const) {
      const uiSrc = readFileSync(resolve(WEB_ROOT, uiFile), "utf8");
      if (!uiSrc.includes("data-instant:transition-none")) {
        violations.push(
          `web/${uiFile} [Transition overlay primitive must include Base UI 1.10 data-instant:transition-none guard]`,
        );
      }
    }
    for (const uiFile of [
      "src/components/ui/input.tsx",
      "src/components/ui/textarea.tsx",
      "src/components/ui/questionnaire.tsx",
    ] as const) {
      const uiSrc = readFileSync(resolve(WEB_ROOT, uiFile), "utf8");
      if (!uiSrc.includes("useImeEnterGuard")) {
        violations.push(
          `web/${uiFile} [Text input primitive must integrate useImeEnterGuard() for Vietnamese Telex/VNI IME safety]`,
        );
      }
    }

    // 16. Menu radio groups must live inside a *Group wrapper, and ItemMedia must use semantic tone/shape variants
    for (const filePath of sourceFiles) {
      if (!filePath.endsWith(".tsx")) continue;
      const rel = relative(REPO_ROOT, filePath).replaceAll("\\", "/");
      if (rel.startsWith("web/src/components/ui/")) continue;
      const content = readFileSync(filePath, "utf8");

      for (const m of content.matchAll(
        /<(?:DropdownMenu|ContextMenu)Content\b[^>]*>\s*<(?:DropdownMenu|ContextMenu)RadioGroup\b/g,
      )) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Wrap MenuRadioGroup inside MenuGroup per shadcn Base UI composition rules]`,
        );
      }

      for (const m of content.matchAll(/<ItemMedia\b([\s\S]{0,240}?)>/g)) {
        const attrs = m[1] ?? "";
        if (/\bclassName=[^>\n]*\b(?:bg-(?:destructive|muted|surface)|text-(?:brand|destructive|muted-foreground))\b/.test(attrs)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Use ItemMedia built-in tone/shape variants instead of overriding colors via className]`,
          );
        }
      }
    }

    // 17. Hardened Chart primitive must stay 100% CSP-safe (zero <style> injection / zero ChartStyle)
    const chartSrc = readFileSync(resolve(WEB_ROOT, "src/components/ui/chart.tsx"), "utf8");
    if (/<style\b|ChartStyle\b/.test(chartSrc)) {
      violations.push(
        "web/src/components/ui/chart.tsx [Chart primitive must use OKLCH semantic tokens without <style> injection]",
      );
    }

    // 18. All code blocks in feature/app code must use canonical HighlightedCodeBlock, and UI contexts must be memoized
    for (const filePath of sourceFiles) {
      if (!filePath.endsWith(".tsx")) continue;
      const rel = relative(REPO_ROOT, filePath).replaceAll("\\", "/");
      const content = readFileSync(filePath, "utf8");

      if (rel.startsWith("web/src/components/ui/")) {
        for (const m of content.matchAll(/Context\s+value=\{\{[^}]+\}\}/g)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Memoize React Context value in UI primitive with React.useMemo]`,
          );
        }
        continue;
      }

      if (
        rel !== "web/src/components/highlighted-code-block.tsx" &&
        content.includes("@/components/ui/code-block")
      ) {
        violations.push(
          `${rel} [Use canonical <HighlightedCodeBlock> instead of importing @/components/ui/code-block directly]`,
        );
      }

      // 19. Guard against ARIA, Container Query, ButtonGroup, and non-chart token regressions
      for (const m of content.matchAll(/<ItemButton\b[^>]*\brole=["']listitem["']/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Do not pass role="listitem" onto <ItemButton>; ui/item.tsx wraps list items automatically without breaking <button> semantics]`,
        );
      }

      for (const m of content.matchAll(/<ChartContainer\b[^>]*\brole=["']img["']/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Use role="region" on <ChartContainer> instead of role="img" so Recharts accessibilityLayer stays WCAG nested-interactive compliant]`,
        );
      }

      for (const m of content.matchAll(/<CardHeader\b[^>]*@[^"'\s>]*\/card-header/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [CardHeader cannot query its own @container/card-header; apply @.../card-header classes to a child element]`,
        );
      }

      for (const m of content.matchAll(/<ButtonGroup\b[^>]*\bflex-wrap\b/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Do not put flex-wrap on <ButtonGroup>; use a flex-wrap div with gap-1.5 for wrapping action buttons]`,
        );
      }

      if (!rel.includes("chart")) {
        for (const m of content.matchAll(/\btext-chart-[1-5]\b/g)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [Reserve text-chart-* tokens for charts; use semantic status text tokens like text-warning-text]`,
          );
        }
      }

      // 20. Guard against TraceLine-as-trigger, dead scrollbar-none, un-faded ScrollArea, and semantic <time> regressions
      for (const m of content.matchAll(/render=\{\s*<TraceLine\b/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Never pass <TraceLine> to trigger render prop (rules/chat.md); wrap <TraceLine> inside a button trigger]`,
        );
      }

      for (const m of content.matchAll(/<time\b([^>]*)>/g)) {
        const attrs = m[1] ?? "";
        if (!/\bdateTime=/.test(attrs)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [<time> elements must include a machine-readable dateTime attribute]`,
          );
        }
      }

      for (const m of content.matchAll(/<ScrollArea\b([\s\S]{0,240}?)>/g)) {
        const attrs = m[1] ?? "";
        if (!/scroll-fade/.test(attrs)) {
          const line = content.slice(0, m.index).split("\n").length;
          violations.push(
            `${rel}:${line} [<ScrollArea> must pass a scroll-fade* utility in viewportClassName for consistent edge fading]`,
          );
        }
      }
    }

    // 21. Enforce canonical shadcn/tailwind.css `no-scrollbar` and Tailwind v4 native aspect fractions across all web/src
    for (const filePath of sourceFiles) {
      if (!filePath.endsWith(".tsx")) continue;
      const rel = relative(REPO_ROOT, filePath).replaceAll("\\", "/");
      const content = readFileSync(filePath, "utf8");
      for (const m of content.matchAll(/\bscrollbar-none\b/g)) {
        const line = content.slice(0, m.index).split("\n").length;
        violations.push(
          `${rel}:${line} [Use canonical shadcn/tailwind.css 'no-scrollbar' utility instead of 'scrollbar-none']`,
        );
      }
    }
    const aspectRatioSrc = readFileSync(
      resolve(WEB_ROOT, "src/components/ui/aspect-ratio.tsx"),
      "utf8",
    );
    if (/\baspect-\[\d+\/\d+\]/.test(aspectRatioSrc)) {
      violations.push(
        "web/src/components/ui/aspect-ratio.tsx [Use Tailwind v4 native aspect-4/3 fraction utilities instead of arbitrary aspect-[...]]",
      );
    }

    // 9. Global CommandPalette shortcut (Cmd/Ctrl+K) must stay mounted in AppShell
    const appShellSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/layout/app-shell.tsx"),
      "utf8",
    );
    const commandPaletteSrc = readFileSync(
      resolve(WEB_ROOT, "src/components/command-palette.tsx"),
      "utf8",
    );
    if (!appShellSrc.includes('addEventListener("keydown"') || !appShellSrc.includes('=== "k"')) {
      violations.push(
        "web/src/features/layout/app-shell.tsx [Global Cmd/Ctrl+K listener must stay registered in AppShell so lazy CommandPalette opens on shortcut]",
      );
    }
    if (commandPaletteSrc.includes('addEventListener("keydown"')) {
      violations.push(
        "web/src/components/command-palette.tsx [Duplicate Cmd/Ctrl+K listener must not live inside lazy CommandPalette]",
      );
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
    const cfSharedConfig = readFileSync(resolve(REPO_ROOT, "cloudflare/shared-config.ts"), "utf8");
    const cfWorker = readFileSync(resolve(REPO_ROOT, "cloudflare/worker.ts"), "utf8");
    const cfEdgeWorker = readFileSync(resolve(REPO_ROOT, "cloudflare/edge-worker.ts"), "utf8");
    const cfHeaders = readFileSync(resolve(WEB_ROOT, "public/_headers"), "utf8");
    const dockerfile = readFileSync(resolve(REPO_ROOT, "Dockerfile"), "utf8");
    const compose = readFileSync(resolve(REPO_ROOT, "compose.yaml"), "utf8");

    assert.match(cfConfig, /maxInstances:\s*1\b/);
    assert.match(cfConfig, /workersDev:\s*false/);
    assert.match(cfConfig, /previewUrls:\s*false/);
    assert.match(cfConfig, /notFoundHandling:\s*["']none["']/);
    assert.match(cfConfig, /enable_ctx_exports/);
    assert.match(cfSharedConfig, /redactQueryString:\s*true/);
    assert.match(cfSharedConfig, /workersDev:\s*false/);
    assert.match(cfSharedConfig, /previewUrls:\s*false/);
    assert.match(cfSharedConfig, /notFoundHandling:\s*["']none["']/);
    assert.match(cfWorker, /interceptOutboundHttp\(\s*["']r2\.vazy\.internal["']/);
    assert.equal(/interceptOutboundHttp\(\s*["']https?:\/\//.test(cfWorker), false);
    assert.match(cfWorker, /ctx\.exports\.VazyRuntimeDO\.getByName\(/);
    assert.match(cfEdgeWorker, /isMissingStaticAssetPath/);
    assert.equal(/\bwss:\s/.test(cfHeaders), false, "web/public/_headers must not allow wildcard wss:");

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

  it("executes cloudflare/edge-worker.ts runtime routing, 404 asset guard, and strict headers", async () => {
    const edgeWorkerUrl = pathToFileURL(resolve(REPO_ROOT, "cloudflare/edge-worker.ts")).href;
    const mod = (await import(edgeWorkerUrl)) as {
      default: {
        fetch: (
          request: Request,
          env: { ASSETS: { fetch: (req: Request) => Promise<Response> } },
        ) => Promise<Response>;
      };
    };
    const edgeWorker = mod.default;
    const mockAssets = {
      fetch: async (req: Request): Promise<Response> => {
        const u = new URL(req.url);
        if (u.pathname === "/index.html") {
          return new Response("<!doctype html><html><body>Vazy</body></html>", {
            status: 200,
            headers: { "Content-Type": "text/html; charset=utf-8" },
          });
        }
        return new Response("Not Found", { status: 404 });
      },
    };
    const env = { ASSETS: mockAssets };

    // 1. Missing hashed asset must return 404 no-store (never 200 text/html immutable)
    const missingAsset = await edgeWorker.fetch(
      new Request("https://vazy.muoi.net/assets/stale-chunk.js"),
      env,
    );
    assert.equal(missingAsset.status, 404);
    assert.equal(missingAsset.headers.get("Cache-Control"), "no-store");
    assert.equal(
      missingAsset.headers.get("Strict-Transport-Security"),
      "max-age=31536000; includeSubDomains; preload",
    );

    // 2. Missing static file with long extension (.webmanifest) must also return 404 no-store
    const missingManifest = await edgeWorker.fetch(
      new Request("https://vazy.muoi.net/site.webmanifest"),
      env,
    );
    assert.equal(missingManifest.status, 404);
    assert.equal(missingManifest.headers.get("Cache-Control"), "no-store");

    // 3. SPA client route serves /index.html with strict CSP + exact wss origin + no-cache
    const spaRes = await edgeWorker.fetch(new Request("https://vazy.muoi.net/inbox"), env);
    assert.equal(spaRes.status, 200);
    assert.equal(spaRes.headers.get("Cache-Control"), "no-cache");
    const csp = spaRes.headers.get("Content-Security-Policy") ?? "";
    assert.match(csp, /connect-src 'self' wss:\/\/vazy\.muoi\.net https:\/\/challenges\.cloudflare\.com/);
    assert.match(csp, /require-trusted-types-for 'script'/);
    assert.match(csp, /trusted-types vazy-turnstile/);
    assert.equal(spaRes.headers.get("X-Frame-Options"), "DENY");

    // 4. Unconfigured /api/* route fails closed with 502 JSON
    const apiRes = await edgeWorker.fetch(
      new Request("https://vazy.muoi.net/api/v1/health"),
      env,
    );
    assert.equal(apiRes.status, 502);
    assert.equal(apiRes.headers.get("Cache-Control"), "no-store");
    const apiBody = (await apiRes.json()) as { error: { code: string; message: string } };
    assert.equal(apiBody.error.code, "origin_route_unconfigured");

    // 5. Non-canonical traversal/double-slash path fails closed with 400
    const badPath = await edgeWorker.fetch(
      new Request("https://vazy.muoi.net//api/v1/auth/me"),
      env,
    );
    assert.equal(badPath.status, 400);
    assert.equal(badPath.headers.get("Cache-Control"), "no-store");

    // 6. Non-GET/HEAD on SPA route fails closed with 405
    const postSpa = await edgeWorker.fetch(
      new Request("https://vazy.muoi.net/inbox", { method: "POST" }),
      env,
    );
    assert.equal(postSpa.status, 405);
    assert.equal(postSpa.headers.get("Allow"), "GET, HEAD");
  });
});
