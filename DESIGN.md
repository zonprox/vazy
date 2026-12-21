---
name: Muoi Design Standard
foundations:
  web: "shadcn/ui (base-luma · @base-ui/react · Tailwind CSS v4 · Baseline 2026+)"
  apple: "Apple Human Interface Guidelines (2026 · SwiftUI · Liquid Glass)"
  desktop: "Rust GPUI (120Hz Native GPU · Shared Semantic Tokens)"
preset: "b1VlIttI"
presetUrl: "https://ui.shadcn.com/create?preset=b1VlIttI"
base: "base"
style: "base-luma"
iconLibrary:
  web: "lucide-react"
  apple: "SF Symbols"
registry: "private internal (built locally to dist-registry/, never published under public/)"
colors:
  space: oklch
  mode: light-dark
  background: "light-dark(oklch(1 0 0), oklch(0.145 0 0))"
  surface: "light-dark(oklch(0.97 0 0), oklch(0.18 0 0))"
  foreground: "light-dark(oklch(0.145 0 0), oklch(0.985 0 0))"
  card: "light-dark(oklch(1 0 0), oklch(0.205 0 0))"
  primary: "light-dark(oklch(0.205 0 0), oklch(0.922 0 0))"
  primaryForeground: "light-dark(oklch(0.985 0 0), oklch(0.205 0 0))"
  muted: "light-dark(oklch(0.97 0 0), oklch(0.269 0 0))"
  mutedForeground: "light-dark(oklch(0.515 0 0), oklch(0.708 0 0))"
  destructive: "light-dark(oklch(0.535 0.215 27), oklch(0.65 0.20 24))"
  destructiveText: "light-dark(oklch(0.535 0.215 27), oklch(0.84 0.08 24))"
  border: "light-dark(oklch(0.90 0 0), oklch(1 0 0 / 12%))"
  input: "light-dark(oklch(0.922 0 0), oklch(1 0 0 / 15%))"
  inputBorder: "light-dark(oklch(0.64 0 0), oklch(1 0 0 / 30%))"
  ring: "light-dark(oklch(0.556 0 0), oklch(0.65 0 0))"
  brand: "light-dark(oklch(0.522 0.177 256), oklch(0.669 0.18 252))"
  statusLive: "light-dark(oklch(0.568 0.152 148), oklch(0.756 0.208 147))"
typography:
  webSans: '"Inter Variable", ui-sans-serif, system-ui, -apple-system, sans-serif'
  webMono: '"Geist Mono Variable", ui-monospace, SFMono-Regular, Menlo, monospace'
  appleSans: "SF Pro (system Dynamic Type — never embed)"
  appleMono: "SF Mono (system monospaced)"
  subsets: ["latin", "vietnamese"]
radius:
  base: "0.625rem"
  sm: "calc(var(--radius) * 0.6)"
  md: "calc(var(--radius) * 0.8)"
  lg: "var(--radius)"
  xl: "calc(var(--radius) * 1.4)"
  2xl: "calc(var(--radius) * 1.8)"
  3xl: "calc(var(--radius) * 2.2)"
  4xl: "calc(var(--radius) * 2.6)"
accessibility:
  standard: "WCAG 2.2 AA"
  textContrastMin: "4.5:1"
  uiBoundaryContrastMin: "3.0:1"
  touchTargetMobile: "44x44px (44x44pt iOS)"
  targetDesktop: "36x36px web (28x28pt macOS)"
---

# Muoi Design Standard (`shadcn/ui` × Apple HIG · Zero Legacy)

Single source of truth for every product in the **Muoi** ecosystem (**muoi.net**, **An Vy**, **Signy**, **Zaly**, and future Web, Apple Native, and Desktop applications).

Built on two modern pillars with **zero legacy patterns**:

1. **Web Foundation:** `shadcn/ui` (`--base base --preset b1VlIttI`, `base-luma` on `@base-ui/react`, Tailwind CSS v4, React 19, `lucide-react`) paired with **Baseline 2026+ Web Platform APIs**.
2. **Native & Spatial Foundation:** **Apple Human Interface Guidelines (2026)** — two-layer **Liquid Glass** material discipline, Dynamic Type, semantic system tokens, and SwiftUI-first architecture.

---

## 1. Design Philosophy & Principles

Every screen in a Muoi product must pass Apple's eight principles (`design-principles.md`, June 2026) filtered through Muoi's crystal minimalism (*remove until only the essential remains*):

| Principle | Muoi Standard | Verification Question |
| :--- | :--- | :--- |
| **Purpose** | One clear job per view | What single task does this screen complete? |
| **Agency** | Reversible actions, explicit escape paths | Can users cancel, undo, and recover without friction? |
| **Responsibility** | Zero-Trust UI, transparent intent, zero dark patterns | Are permissions, destructive impact, and data boundaries obvious? |
| **Familiarity** | Platform-native navigation and controls | Does it feel native on Web, iOS, iPadOS, and macOS? |
| **Flexibility** | Container-driven layout, Dynamic Type, all inputs | Does it hold at 320px, AX5 text, keyboard-only, and High Contrast? |
| **Simplicity** | Smart conciseness (*tinh gọn thông minh*), zero clutter | Does every element and sentence earn its place without feeling bare? |
| **Craft** | Verified contrast, concentric radii, crisp Vietnamese diacritics | Are alignment, spacing, typography, and motion finished? |
| **Delight** | One signature focal moment; everything else quiet | Is boldness spent once, never scattered as decoration? |

### The Two-Layer Material Model (`materials.md › Liquid Glass`)

Every interface splits strictly into **two layers**:

```text
┌──────────────────────────────────────────────────────────────────────┐
│ Functional Layer  (Floating navigation, toolbars, docks, sheets,     │
│ popovers, drawers) — ONLY layer permitted to use Liquid Glass / blur │
├──────────────────────────────────────────────────────────────────────┤
│ Content Layer     (Canvas, sections, cards, lists, tables, media)    │
│ — ALWAYS opaque surfaces or standard materials. NEVER Liquid Glass.  │
└──────────────────────────────────────────────────────────────────────┘
```

- **Never** apply `backdrop-filter` / Liquid Glass to page backgrounds, cards, list rows, or stacked glass-on-glass surfaces.
- **Color budget (`branding.md`, `buttons.md`):** Keep canvas surfaces monochrome neutral (`--background`, `--surface`, `--card`). Reserve global system blue (`--brand`) strictly for primary emphasis, active indicators, and editorial links — **at most 1–2 prominent tinted actions per view**.

### Smart Conciseness & Content Design (`writing.md` · *Tinh gọn thông minh*)

Minimalism does **not** mean stripping interfaces down to cold, robotic fragments — nor stuffing narrow technical jargon into general headings. Muoi practices **Smart Conciseness (*Tinh gọn thông minh*)**: clean, scope-accurate, human-centered writing that maximizes clarity, warmth, and authority in the fewest purposeful words.

- **Avoid all three anti-patterns:**
  - **Bloated copy (Forbidden):** Marketing filler, stacked adjectives, repetitive trust badges, and padded paragraphs that obscure the point.
  - **Over-stripped copy (Forbidden):** Dry keyword lists or clipped fragments that erase context, warmth, or why the user should care.
  - **Scope-mismatched copy (Forbidden):** Putting implementation-specific stack jargon (*e.g., "pure-Rust desktop apps"*, *"Astro notes"*) or fixed item lists into general directory headers, hero statements, or navigation chrome.
  - **Smart Conciseness (Required):** Every sentence matches its container's scope and earns its keep by pairing **clear substance** (*what it is / what it does*) with **felt value or unmistakable voice** (*why it matters*).

#### Copy Depth by Surface Tier

| Surface Tier | Target Density | Voice & Craft Rule |
| :--- | :--- | :--- |
| **Micro-UI (Buttons, Nav, Tabs, Status)** | 1–3 words | Outcome-first action verbs (*"Save changes"*, *"Copy email"*, *"Start a brief"*). Never generic *"Submit"* or *"OK"*. Never repeat identical helper notes across adjacent controls. |
| **Section & Directory Headers** | Eyebrow (2–4 words) + Title (1–3 words) + Subtitle (1 crisp sentence) | Describe the **whole scope** of the container cleanly in human terms. Never echo the same noun across eyebrow and title, and never narrow a general directory to one item's language or runtime. |
| **Cards & Feature Lists** | Crisp title + 1–2 balanced lines | State **both** the capability and the user payoff in the summary; reserve concrete stack badges and runtime metrics for deliverables, tags, and specs. Keep sibling cards visually rhythmic. |
| **Editorial & Brand Surfaces (About, Onboarding, Case Studies, Manifestos)** | `55–65ch` measure · 2–3 rhythmic sentences per lead · structured 2–3 chapter arcs | Allow the narrative to breathe. Ground abstract craft in concrete, sensory truth — on Muoi properties, anchor brand storytelling in how salt crystallizes naturally from **sun, wind, and patience** (distilling away excess until only clear, enduring crystal remains). |
| **Errors, Security & Destructive Prompts** | 1–2 direct sentences | Explain what happened, the real impact, and the exact recovery step without apologizing or leaking internal system paths/stack traces. |

#### Content Architecture, Scope & Clean Terminology

Every Muoi product must enforce six structural content rules across UI strings, SEO metadata, Open Graph cards, feeds, and structured data:

1. **Scope Fidelity (Right Abstraction Level):** General surfaces (Home Hero, directory headers, category indices, archive `<title>`/`<meta>`, footers) must describe the full domain they represent — never leak a single product's stack or runtime upward. Concrete technical proofs (`Rust + GPUI`, `Pure Go`, `SwiftUI`, `~270 MB RAM`) belong inside individual product cards, case studies, deliverable bullets, and dedicated architecture sections.
2. **Zero Header Echo (`Eyebrow ≠ Title ≠ Subtitle`):** Treat eyebrow, title, and subtitle as one progressive hierarchy with zero word repetition. Never stack `Dự án tiêu biểu` over `Dự án` or `Khởi động dự án` over `Bắt đầu dự án tiếp theo?`; pair distinct frames instead (*e.g., `Nổi bật tại Muối` → `Dự án`, `Toàn bộ danh mục` → `Dự án`, `Liên hệ trực tiếp` → `Bắt đầu dự án tiếp theo?`*).
3. **Canonical Vocabulary (One Concept, One Term):** Assign one clean, natural noun per destination and reuse it verbatim across navigation, hero CTAs, headings, and breadcrumbs (*e.g., always `Dự án` / `Projects` — never mix `Dự án`, `Tác phẩm`, and `Selected archive` for the same route*). Avoid grandiose or mismatched labels (*e.g., prefer `Ghi chép kỹ thuật` / `Engineering notes` over `Tạp chí kỹ thuật` for studio engineering posts*).
4. **Timeless & Scalable Copy (Zero Fragile Hardcoding):** Never hardcode mutable item counts (*`"Explore all 3 projects"`*) or fixed product rosters into shared CTAs, directory blurbs, or reusable editorial blocks that must remain accurate as products launch or retire. Compute dynamic counts from live data (`${items.length}`) only where counts genuinely help scanning.
5. **Single-Source Fact Placement (Zero Cross-Section Repetition):** State recurring facts once in their primary home rather than echoing them across neighboring blocks — e.g., founding year (`2023`) lives in Hero metrics and the Footer badge (never repeated in adjacent bios or footer descriptions); response SLA (`<24h`) lives in the Hero metric, Quick-Contact badge, and FAQ timeline answer (never repeated across contact prompts); language lists live in the dedicated stack/metric slot rather than stuffed into headlines.
6. **Metadata Parity & Public IP Hygiene:** Keep `<title>` (`50–60` chars), `<meta name="description">` (`135–155` chars), OG cards, `llms.txt`, and JSON-LD `knowsAbout` synchronized with visible user-facing content, balanced across supported languages (never list 3 of 4 core languages), and completely free of internal architecture recipes or leaked identifiers.

#### Calibration Examples (VI & EN)

| Anti-Pattern | Smart Conciseness (Muoi Standard) |
| :--- | :--- |
| *Wrong scope + mixed term (VI):* `"Tác phẩm chọn lọc / Dự án / Sản phẩm chủ lực và phần mềm desktop native thuần Rust do Muối phát triển."` | `"Nổi bật tại Muối / Dự án / Sản phẩm chủ lực, công cụ mã nguồn mở và hệ thống phần mềm do Muối trực tiếp kiến trúc và phát triển."` |
| *Wrong scope + hardcoded count (EN):* `"Selected archive / Projects / Pure-Rust desktop apps (GPUI) and Go systems"` · `"Explore all 3 projects"` | `"Complete directory / Projects / Flagship products, open-source tools, and production systems directly architected and engineered at Muoi."` · `"Explore all projects"` |
| *Too stripped (VI):* `"Tinh gọn đến bản chất — cách chúng tôi viết phần mềm."` | `"Muối kết tinh từ nắng, gió và sự kiên nhẫn — gạn bỏ điều dư thừa để giữ lại phần tinh khiết nhất. Đó cũng là cách chúng tôi kiến tạo phần mềm."` |
| *Too bloated (VI):* `"Chúng tôi tự hào cung cấp các giải pháp công nghệ đột phá, toàn diện và đẳng cấp thế giới giúp tối ưu hóa mọi quy trình kinh doanh của bạn."` | `"Kiến tạo ứng dụng Web, Mobile, Desktop native và hệ thống Zero-Trust nhanh, gọn và bền bỉ."` |
| *Header echo + repeated fact (VI):* `"Khởi động dự án / Bắt đầu dự án tiếp theo? / Phản hồi trong 24 giờ."` (repeated across hero, dock, contact) | `"Liên hệ trực tiếp / Bắt đầu dự án tiếp theo? / Trao đổi thẳng về phạm vi, kiến trúc và tiến độ triển khai."` |

#### Pre-Ship Editorial Check (5 Questions)

1. **Signal:** Does every sentence deliver concrete user value or unmistakable brand truth?
2. **Scope Fidelity:** Does every heading, eyebrow, subtitle, and meta tag match the full abstraction level of its container without leaking single-item tech jargon upward?
3. **Zero Repetition:** Is every concept named with one canonical term, with zero noun echo across eyebrow/title/subtitle and zero redundant facts (`2023`, `<24h`, language lists) across adjacent blocks?
4. **Scalability:** Will this copy still read cleanly and accurately after adding 5 new projects or features without manual text edits?
5. **Bilingual Authenticity:** Do Vietnamese and English each read naturally in their own cadence — never stiff word-for-word translation?

---

## 2. Unified Semantic Color System (OKLCH · WCAG 2.2 AA)

All colors are defined in **OKLCH**, verified **100% inside the sRGB gamut**, and bound via CSS Baseline `light-dark()` with `<meta name="color-scheme" content="light dark">` for zero-FOUC rendering.

| Web Token | Light (OKLCH) | Dark (OKLCH) | Apple HIG Semantic Role | Verified WCAG 2.2 AA Pairing |
| :--- | :--- | :--- | :--- | :--- |
| `--background` | `oklch(1 0 0)` | `oklch(0.145 0 0)` | `systemBackground` | Canvas floor (`#FFFFFF` / `#0A0A0A`) |
| `--surface` | `oklch(0.97 0 0)` | `oklch(0.18 0 0)` | `secondarySystemBackground` | Elevated cards, sidebars, subtle containers |
| `--foreground` | `oklch(0.145 0 0)` | `oklch(0.985 0 0)` | `label` | `19.79:1` (L) / `18.96:1` (D) on `--background` |
| `--card` | `oklch(1 0 0)` | `oklch(0.205 0 0)` | `secondarySystemGroupedBackground` | `19.79:1` (L) / `17.16:1` (D) with `--card-foreground` |
| `--primary` | `oklch(0.205 0 0)` | `oklch(0.922 0 0)` | Monochrome primary fill | `17.16:1` (L) / `14.22:1` (D) with `--primary-foreground` |
| `--primary-foreground` | `oklch(0.985 0 0)` | `oklch(0.205 0 0)` | Inverted primary label | Pairs with `--primary` and `--brand` |
| `--muted` | `oklch(0.97 0 0)` | `oklch(0.269 0 0)` | `tertiarySystemFill` | Muted controls and subtle hover fills |
| `--muted-foreground` | `oklch(0.515 0 0)` | `oklch(0.708 0 0)` | `secondaryLabel` | `5.63:1` bg / `5.16:1` muted (L); `6.91:1` card (D) |
| `--destructive` | `oklch(0.535 0.215 27)` | `oklch(0.65 0.20 24)` | `systemRed` (fill) | `5.78:1` white on solid (L); soft fill base (D) |
| `--destructive-text` | `oklch(0.535 0.215 27)` | `oklch(0.84 0.08 24)` | `systemRed` (vibrant text) | `5.30:1` on `/10` (L); `5.89:1` on `/20` (D) |
| `--border` | `oklch(0.90 0 0)` | `oklch(1 0 0 / 12%)` | `separator` | Hairline structural boundaries |
| `--input` | `oklch(0.922 0 0)` | `oklch(1 0 0 / 15%)` | `secondarySystemFill` | Filled `bg-input/50` input surface |
| `--input-border` | `oklch(0.64 0 0)` | `oklch(1 0 0 / 30%)` | Visible control boundary | `3.36:1` (L) / `6.07:1` (D) — passes SC 1.4.11 |
| `--ring` | `oklch(0.556 0 0)` | `oklch(0.65 0 0)` | Keyboard focus ring | `4.73:1` (L) / `5.54:1` (D) — passes SC 1.4.11 |
| `--brand` | `oklch(0.522 0.177 256)` | `oklch(0.669 0.18 252)` | `systemBlue` (Global Accent) | `5.57:1` on bg (L) / `6.56:1` (D); `5.33:1` (L) / `5.94:1` (D) with `--primary-foreground` |
| `--status-live` | `oklch(0.568 0.152 148)` | `oklch(0.756 0.208 147)` | `systemGreen` | Live status indicator (always paired with text/icon) |
| `--chart-1..5` | Blue · Teal · Amber · Violet · Rose | Lightened equivalents | Data visualization | All 5 sRGB in-gamut, `>= 4.4:1` (L) / `>= 6.4:1` (D) |

### Modern Color Rules (Zero Legacy)

- **Always use `light-dark()` + `color-scheme: light dark`** on `:root` so scrollbars, native controls, and initial paint match OS polarity with zero flash.
- **Always mix dynamic tints in `oklab`** (`color-mix(in oklab, var(--brand) 12%, transparent)`). **Never** use `color-mix(in oklch, ...)` with neutral grays/whites/blacks (avoids Chromium's powerless-hue magenta shift bug).
- **Never convey state by color alone** (WCAG 1.4.1) — pair status colors with icons or text labels.
- **Support `@media (prefers-reduced-transparency: reduce)`, `@media (prefers-contrast: more)`, and `@media (forced-colors: active)`:** Under Reduce Transparency or Increase Contrast, disable `backdrop-filter` on translucent functional chrome (`Header`, `Popover`, `Dialog`, `Drawer`, `Sheet`, `DropdownMenu`, `Select`, `Toast`, `FloatingDock`), switch to solid opaque semantic fills (`--background`, `--popover`), and strengthen `--border` and `--muted-foreground` contrast. Under Forced Colors, use explicit system keywords (`Canvas`, `CanvasText`, `ButtonFace`, `ButtonText`, `Highlight`), never relying solely on `box-shadow`.
- **Layer 2 Product Accent Override (Opt-In):** A product app (e.g., Signy or An Vy) may override only `--primary`, `--primary-foreground`, `--ring`, and `--brand` (for example, using `--brand` as `--primary`), provided `contrast-audit` passes 100% in Light and Dark modes.

---

## 3. Typography & Bilingual Craft

### Typeface Pairing

| Platform | Primary Sans | Monospace (Code, Metrics, IDs) | Loading / System Rule |
| :--- | :--- | :--- | :--- |
| **Web (Astro / Vite)** | `Inter Variable` (`@fontsource-variable/inter`) | `Geist Mono Variable` (`@fontsource-variable/geist-mono`) | Self-host Latin + Vietnamese WOFF2 (`display: 'optional'` on static sites, `font-src 'self'`). Never load external Google Fonts CDN. |
| **Apple Native** | System `SF Pro` (`Font.body`, `.title`, etc.) | System `SF Mono` (`.monospaced()`) | Use native system Dynamic Type (`typography.md`). Never embed Apple system fonts on the web. |
| **Desktop (GPUI)** | Platform system sans / `Inter Variable` | `Geist Mono` | Match OS subpixel/HiDPI rendering and tabular figures. |

### Type Scale & Vietnamese Diacritic Clearance

Stacked Vietnamese diacritics (`ế`, `ộ`, `ử`, `ặ`) clip under tight English display leading. Enforce these floors everywhere:

| Role | Web Scale | Apple Dynamic Type (Default) | Rules |
| :--- | :--- | :--- | :--- |
| **Hero / Large Title** | `clamp(2.5rem, 1.8rem + 3.2vw, 4.5rem)` · `lh 1.12` | Large Title `34pt` (`lh 41pt`) | `text-wrap: balance`, `letter-spacing: -0.024em` |
| **Page Title** | `clamp(2.125rem, 1.55rem + 2.1vw, 3.5rem)` · `lh 1.14` | Title 1 `28pt` (`lh 34pt`) | Exactly one `<h1>` per page |
| **Section Heading** | `clamp(1.75rem, 1.35rem + 1.5vw, 2.75rem)` · `lh 1.16` | Title 2 `22pt` (`lh 28pt`) | `text-wrap: balance` |
| **Body** | `1rem` (`16px`) · `lh 1.6` | Body `17pt` iOS / `13pt` macOS | `text-wrap: pretty`, `font-optical-sizing: auto` |
| **Caption / Meta** | `0.8125rem–0.875rem` (never `< 12px` web) | Footnote `13pt` / Caption `12pt` (min `11pt` iOS, `10pt` macOS) | Avoid Thin/Ultralight weights on small text |
| **Metrics / Tables** | `font-variant-numeric: tabular-nums` | `.monospacedDigit()` | Mandatory for numbers, prices, dates, counters |

---

## 4. Web Standard (`shadcn/ui` `base-luma` + Baseline 2026+)

### Component System (`components.json` Single Source of Truth)

- **Headless primitives:** `@base-ui/react` (`--base base`, **mandatory** — preset codes do not encode the base library).
- **Visual preset:** `b1VlIttI` (`base-luma`, `neutral`, `--radius: 0.625rem`, `lucide-react`, `menuAccent: "subtle"`).
- **Composition rules:**
  - Always compose links/triggers via Base UI's `render` prop (`<Button render={<a href="..." />} nativeButton={false} />`) — never Radix `asChild`.
  - Use `data-icon="inline-start"` / `data-icon="inline-end"` on icons inside buttons; let component CSS size icons (`[&_svg:not([class*='size-'])]:size-4`).
  - Use `gap-*` (Flex/Grid) instead of `space-x-*` / `space-y-*`.
  - Keep `rsc: false` in non-Next.js apps (Astro, Vite) and omit `"use client"` directives.
  - Use `size="sm"` and `.density-compact` for data-heavy admin tables rather than inventing a second style.

### Geometry, Elevation & Unified Floating Dock

| Component / Surface | Radius | Size / Spacing | Surface Treatment |
| :--- | :--- | :--- | :--- |
| **Button** | `rounded-4xl` (`26px` pill) | `h-9` default · `h-8` sm · `h-11` lg (`44px` touch) | `focus-visible:ring-3 focus-visible:ring-ring/30`; `text-destructive-text` on soft destructive; `text-brand` on links |
| **Input / Select / Textarea** | `rounded-3xl` / `rounded-2xl` (textarea) | `h-9` (`min-h-[44px]` touch / `>= 16px` font on iOS) | `bg-input/50 border-input-border/75 hover:border-input-border focus-visible:border-ring` |
| **Card** | `rounded-4xl` (`26px`) | `[--card-spacing:--spacing(6)]` (`sm`: `4`) | Opaque `bg-card` / `bg-surface` + hairline `border-border/80`, never glass |
| **Dialog / Drawer / Sheet** | `rounded-4xl` | Responsive: `Dialog` (`>= 640px`) / `Drawer` (`< 640px`) | `shadow-xl`, `ring-1 ring-foreground/5 dark:ring-foreground/10`, localized `closeLabel`, explicit close button + swipe handle on mobile `Drawer` |
| **Popover / Menu** | `rounded-3xl` container, `rounded-2xl` items | Concentric `p-1.5` container, `px-3 py-2` items | `shadow-lg`, `backdrop-blur-md` allowed strictly on floating functional overlays |
| **Floating Dock Controls** | `rounded-full` (`size="icon-lg"`, `44×44px`) | Stacked `gap-2.5`, `right-4 bottom-[max(1.25rem,env(safe-area-inset-bottom))]` | Unified shape & elevation: Scroll-to-Top (`border-border/80 bg-card/95 shadow-md backdrop-blur-md`) and Primary Contact in global system blue (`border-brand/80 bg-brand/95 text-primary-foreground shadow-md backdrop-blur-md hover:bg-brand`). Zero ad-hoc custom CSS orbs. |

### Modern CSS Architecture (Baseline 2026+ · Zero Legacy)

- **Cascade & Selectors:** Use Tailwind v4 `@layer`, native CSS nesting, `:has()`, `:is()`/`:where()`, `:not()`, and `@scope` instead of BEM or JS class juggling. Prefer logical properties (`inline-size`, `margin-inline`, `padding-block`, `inset-inline-start`) when layout should adapt to writing modes.
- **Layout:**
  - **Flexbox** for 1D rows/toolbars (`flex-wrap: wrap`, progressive `flex-wrap: balance`, `align-items: safe center`, `min-inline-size: 0` on truncating children).
  - **CSS Grid + `subgrid`** (Baseline Widely Available) for aligned card rows across siblings. **Critical Containment Rule:** Never place `container-type: inline-size` (`@container/*`) on the same element as `grid-template-rows: subgrid` (CSS Containment disables `subgrid`, collapsing rows and causing text overlap). Keep `row-span-N` matched exactly to direct card children (do not nest `subgrid` inside `CardHeader`).
  - **Container Queries** (`container-type: inline-size`, `cqi` units) for component-scoped responsiveness; always define `@container/<name>` on an **ancestor wrapper** — an element can never query its own container. Reserve `@media` for viewport chrome and user preferences (`prefers-color-scheme`, `prefers-reduced-motion`, `prefers-reduced-transparency`, `prefers-contrast`, `forced-colors`).
  - **Viewport & Overflow:** Use `dvh` / `dvb` (never `100vw`), `aspect-ratio` on media, `overflow: clip` for non-scroll clipping, `overscroll-behavior: contain` on nested scroll containers, and scope `scrollbar-gutter: stable` to fine-pointer desktop (`@media (min-width: 64rem) and (hover: hover)`) so mobile drawers keep symmetric viewport insets.
- **Compositor-Only Motion:**
  - Animate **only** `transform` and `opacity`. Never animate `background-position`, `width`/`height`, or `filter: blur()`.
  - Use `@view-transition { navigation: auto }`, `@starting-style`, and `transition-behavior: allow-discrete` gated strictly inside `@media (prefers-reduced-motion: no-preference)`. Scope scroll-driven section reveals (`animation-timeline: view()`) to fine-pointer desktop (`@media (min-width: 48rem) and (hover: hover)`) so mobile avoids extra `ViewTimeline` overhead on offscreen `content-visibility: auto` sections.
  - Apply `content-visibility: auto` paired with `contain-intrinsic-size` on off-screen page sections, and pause offscreen animations via targeted animated class selectors (never `[data-anim-paused="true"] *` universal subtree invalidation).

### Modern Forms & Interaction Discipline

- **Composition:** Wrap forms in `FieldGroup` + `Field` + `FieldLabel` + `FieldError` with `data-invalid` / `aria-invalid` and `aria-describedby`.
- **Validation Timing Matrix:**
  1. `input` — clear existing error as soon as resolved (never nag mid-keystroke).
  2. `blur` — validate edited fields contextually.
  3. `submit` — block invalid submission and move focus to the first invalid control.
- **Input Ergonomics:** Set `autocomplete`, `inputmode`, `enterkeyhint`, and `autocorrect="off" autocapitalize="none" spellcheck="false"` on identifiers (email, username, codes). Use single-field `<input type="text" inputmode="numeric" autocomplete="one-time-code">` for OTPs — never split 6-box inputs or `type="number"`.
- **Vietnamese IME Safety:** Guard all Enter-to-submit inputs and chat composers with `useImeEnterGuard()` (`KeyboardEvent.isComposing` + Safari `compositionend` grace window) so Telex/VNI diacritics never submit prematurely.
- **Stable Responsive Triggers & Overlay Focus Handoff:** Never unmount/remount an interactive trigger button when switching between desktop `Popover` and mobile `Drawer` on viewport match; anchor `PopoverContent` via `anchor={triggerRef}` and restore focus via `finalFocus`. When an action inside a `Popover` or `Drawer` opens a modal `Dialog`, return `false` from the closing overlay's `finalFocus` and pass `initialFocus` on the `DialogContent` so keyboard focus hands off cleanly inside the modal instead of jumping back to the trigger.

---

## 5. Apple Native Standard (iOS / iPadOS / macOS · SwiftUI + Liquid Glass)

All Apple Native apps in the Muoi ecosystem (such as **An Vy**) target modern **SwiftUI** and **Apple HIG (2026)** directly:

### Liquid Glass Discipline (`liquid-glass.md`)

- **Adopt system components first:** Native `TabView`, `NavigationSplitView`, toolbars, sheets, and popovers automatically receive Liquid Glass and adapt to system **Reduce Transparency**, **Increase Contrast**, and **Reduce Motion**.
- **Custom controls only when essential:** Use SwiftUI `glassEffect(_:in:)` (`Glass.regular` for text-heavy floating panels; `.clear` strictly over rich photo/video media, paired with a `35%` dark dimming layer when bright), `GlassEffectContainer` for grouping nearby morphing controls, and `.buttonStyle(.glass)` / `.buttonStyle(.glassProminent)`.
- **Color on Glass:** Keep labels/symbols monochrome adaptive; tint at most **1–2 prominent actions per screen** via background tint (`.tint(...)` / `.glassProminent`), never tint entire toolbars or content cards.
- **Zero Compatibility Hacks:** Never set `UIDesignRequiresCompatibility` in `Info.plist` (deprecated temporary flag ignored in OS 27+).

### Platform Ergonomics & Cross-Platform Parity

| Concept | Web (`shadcn/ui`) | Apple Native (`SwiftUI`) | Desktop (`Rust GPUI`) |
| :--- | :--- | :--- | :--- |
| **Root Navigation** | Top sticky header / `Sidebar` (`>= 900px`) / Mobile `Sheet` | `TabView` (iOS) → `NavigationSplitView` sidebar (iPadOS/macOS) | Collapsible GPU sidebar + command palette |
| **Transient Task** | `Dialog` (`>= 640px`) / `Drawer` (`< 640px`) | `.sheet` with grabber & `.presentationDetents([.medium, .large])` | Native modal / inspector panel |
| **Inline Menu** | `Popover` / `DropdownMenu` | `.popover` / `Menu` / `.contextMenu` | Anchored GPU popover / native menu |
| **Icons** | `lucide-react` | `SF Symbols` (weight matched to adjacent text) | Vector icon set (consistent stroke weight) |
| **Hit Targets** | `44×44px` mobile · `36×36px` desktop | `44×44pt` iOS/iPadOS · `28×28pt` macOS (`accessibility.md`) | `28×28px` desktop default |
| **Appearance** | `light-dark()` + optional header toggle | Follow OS appearance natively (no custom in-app toggle) | Follow OS appearance + semantic tokens |
| **State & Data** | React 19 + typed contracts | Swift `@Observable` + SwiftData / SQLCipher + OS Keychain | Rust ownership + SQLCipher + OS Keyring |
| **macOS Specifics** | Keyboard shortcuts + focus rings | Every command in Menu Bar, native `Settings` scene, fluid window resize | Native menu bar, standard shortcuts, 120Hz GPU |

---

## 6. Zero-Legacy Ban List

The following legacy patterns are **strictly forbidden** across all Muoi repositories:

| Domain | Forbidden Legacy Pattern | Required Modern Standard |
| :--- | :--- | :--- |
| **shadcn / React** | Radix `asChild`, `"use client"` in Astro/Vite, `React.forwardRef` boilerplate, `tailwind.config.js` | `@base-ui/react` `render` prop, React 19 direct `ref`, Tailwind CSS v4 `@theme inline` |
| **CSS & Tokens** | Raw hex/RGB literals, manual `dark:bg-*` surface overrides, `space-x-*`/`space-y-*`, BEM classes, global `*` resets | Semantic OKLCH `light-dark()` tokens, Flex/Grid `gap-*`, `@layer` + `:has()` + `@scope` |
| **Color Mixing** | `color-mix(in oklch, ..., white/black)` (Chromium magenta neutral bug) | `color-mix(in oklab, ...)` or predefined semantic tokens |
| **Layout** | `100vw` (horizontal scrollbar overflow), fixed pixel breakpoints for cards, `overflow: hidden` masking gaps, `@container` on the same element as `subgrid` or its own query, global `scrollbar-gutter: stable` on mobile | `100%` / `100dvw`, `dvh`, CSS `subgrid` on non-contained cards, `@container` on parent wrapper, `overflow: clip`, desktop-scoped `scrollbar-gutter: stable` |
| **Motion & Glass** | Animating `background-position` or `filter: blur()`, Liquid Glass on content cards, un-gated animations, missing `prefers-reduced-transparency` fallback, global `animation-duration: 0.01ms`, universal `[data-anim-paused] *` selectors | Compositor `transform`/`opacity`, Liquid Glass strictly on functional layer with opaque Reduce Transparency/Contrast fallback, `@media (prefers-reduced-motion: no-preference)`, targeted pause selectors |
| **Copy & Content** | Marketing fluff/filler, over-stripped robotic fragments, misplaced tech jargon in general directory headings, eyebrow/title word echo, inconsistent synonyms, or hardcoded counts/rosters | Smart Conciseness (*tinh gọn thông minh*): scope-accurate headings, canonical terminology, zero cross-section fact repetition, timeless scalable copy, and authentic VI/EN cadence |
| **Forms** | Split 6-box OTP inputs, `type="number"` for codes/phones, validating on every keystroke, Enter submitting mid-IME | Single `autocomplete="one-time-code"` input, `inputmode`, blur/input/submit matrix, `useImeEnterGuard()` |
| **Apple Native** | `UIDesignRequiresCompatibility`, Liquid Glass on list rows/cards, hardcoded colors, fixed device widths, legacy `ObservableObject` | Native SwiftUI Liquid Glass, semantic system colors, size classes, Dynamic Type, `@Observable` |
| **Runtime & Fonts** | Electron wrappers, external Google Fonts CDN, `'unsafe-inline'` CSP, public `/r/*` registry exposure | Static-first Astro / Rust GPUI / SwiftUI, self-hosted WOFF2 Latin+VI, strict SHA-256 CSP, private `dist-registry/` |

---

## 7. Bootstrap, Private Registry & Verification Gate

### Bootstrapping a New Muoi Web App

> [!CAUTION]
> Never emit `dist-registry/` inside `public/` or expose `/r/*` endpoints publicly. Build and consume the private registry strictly from the internal `muoi` repository (`pnpm registry:build` → `dist-registry/`).

```bash
# 1. Initialize with the mandatory Base UI + base-luma preset
pnpm dlx shadcn@latest init --base base --preset b1VlIttI --no-monorepo

# 2. Install hardened Muoi theme, UI primitives, and shared utilities from ../muoi/dist-registry/
pnpm dlx shadcn@latest add \
  ../muoi/dist-registry/theme.json \
  ../muoi/dist-registry/button.json \
  ../muoi/dist-registry/input.json \
  ../muoi/dist-registry/input-group.json \
  ../muoi/dist-registry/field.json \
  ../muoi/dist-registry/card.json \
  ../muoi/dist-registry/dialog.json \
  ../muoi/dist-registry/drawer.json \
  ../muoi/dist-registry/popover.json \
  ../muoi/dist-registry/table.json \
  ../muoi/dist-registry/use-ime-enter-guard.json \
  ../muoi/dist-registry/contrast-audit.json
```

For existing repositories with custom patches, **never** run blind `shadcn apply b1VlIttI`; always inspect with `--diff`:

```bash
pnpm dlx shadcn@latest init --base base --preset b1VlIttI --force --no-reinstall
pnpm dlx shadcn@latest add <component> --diff
```

### Mandatory Pre-Release Verification Gate

Every Muoi web and native release must clear all five checks before shipping:

1. **Token & Contrast Gate:** `pnpm test:tokens` — 100% sRGB in-gamut OKLCH tokens and WCAG 2.2 AA contrast in Light & Dark modes (`>= 4.5:1` text, `>= 3.0:1` UI boundaries).
2. **Type & Static Gate:** `pnpm check` (TypeScript strict / Astro check / Swift strict concurrency / Cargo clippy) with **0 errors, 0 warnings**.
3. **Security & CSP Gate:** Strict SHA-256 CSP (`require-trusted-types-for 'script'`, `trusted-types 'none'`, `frame-ancestors 'none'`, zero `'unsafe-inline'` in scripts/styles), `rel="noopener noreferrer"` on external links, zero leaked internal identifiers.
4. **Accessibility & E2E Gate:** `pnpm test:e2e` across Desktop & Mobile viewports verifying keyboard navigation, focus restoration, `44×44px` touch targets, `0` DevTools Audits issues, and `0` console warnings/errors.
5. **Performance Gate:** Lighthouse **100 / 100 / 100 / 100** (Performance, Accessibility, Best Practices, SEO) on both Mobile and Desktop (`LCP <= 2.5s`, `INP <= 200ms`, `CLS = 0`).
