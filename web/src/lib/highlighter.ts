import * as React from "react";
import type {
  GrammarState,
  HighlighterCore,
  LanguageRegistration,
  ThemeRegistration,
} from "shiki/core";

type SyntaxTokenRole =
  | "syntax-plain"
  | "syntax-keyword"
  | "syntax-string"
  | "syntax-number"
  | "syntax-comment"
  | "syntax-function"
  | "syntax-type"
  | "syntax-tag";

const MAX_HIGHLIGHT_CHARS = 50_000;
const MAX_HIGHLIGHT_LINES = 600;

const TOKEN_ROLE_CLASS: Record<SyntaxTokenRole, string | undefined> = {
  "syntax-plain": undefined,
  "syntax-keyword": "text-syntax-keyword font-medium",
  "syntax-string": "text-syntax-string",
  "syntax-number": "text-syntax-number",
  "syntax-comment": "text-syntax-comment italic",
  "syntax-function": "text-syntax-function",
  "syntax-type": "text-syntax-type",
  "syntax-tag": "text-syntax-tag",
};

const VAZY_SEMANTIC_THEME: ThemeRegistration = {
  name: "vazy-semantic",
  type: "light",
  fg: "syntax-plain",
  bg: "transparent",
  settings: [
    {
      scope: ["comment", "punctuation.definition.comment"],
      settings: { foreground: "syntax-comment" },
    },
    {
      scope: [
        "string",
        "punctuation.definition.string",
        "markup.inline.raw",
        "string.regexp",
      ],
      settings: { foreground: "syntax-string" },
    },
    {
      scope: [
        "constant.numeric",
        "constant.language",
        "constant.character",
        "constant.other",
        "variable.other.constant",
      ],
      settings: { foreground: "syntax-number" },
    },
    {
      scope: [
        "keyword",
        "storage",
        "storage.type",
        "storage.modifier",
        "keyword.operator",
        "markup.heading",
      ],
      settings: { foreground: "syntax-keyword" },
    },
    {
      scope: [
        "entity.name.function",
        "support.function",
        "meta.function-call",
        "variable.function",
      ],
      settings: { foreground: "syntax-function" },
    },
    {
      scope: [
        "entity.name.type",
        "entity.name.class",
        "entity.name.namespace",
        "support.type",
        "support.class",
        "entity.other.inherited-class",
      ],
      settings: { foreground: "syntax-type" },
    },
    {
      scope: [
        "entity.name.tag",
        "support.type.property-name",
        "entity.other.attribute-name",
        "meta.object-literal.key",
        "variable.other.property",
      ],
      settings: { foreground: "syntax-tag" },
    },
  ],
};

type LanguageLoader = () => Promise<{ default: LanguageRegistration[] }>;

const LANGUAGES = {
  json: () => import("shiki/langs/json.mjs"),
  jsonc: () => import("shiki/langs/jsonc.mjs"),
  typescript: () => import("shiki/langs/typescript.mjs"),
  tsx: () => import("shiki/langs/tsx.mjs"),
  javascript: () => import("shiki/langs/javascript.mjs"),
  jsx: () => import("shiki/langs/jsx.mjs"),
  go: () => import("shiki/langs/go.mjs"),
  python: () => import("shiki/langs/python.mjs"),
  bash: () => import("shiki/langs/bash.mjs"),
  sql: () => import("shiki/langs/sql.mjs"),
  yaml: () => import("shiki/langs/yaml.mjs"),
  toml: () => import("shiki/langs/toml.mjs"),
  markdown: () => import("shiki/langs/markdown.mjs"),
  html: () => import("shiki/langs/html.mjs"),
  css: () => import("shiki/langs/css.mjs"),
  xml: () => import("shiki/langs/xml.mjs"),
  docker: () => import("shiki/langs/docker.mjs"),
  diff: () => import("shiki/langs/diff.mjs"),
  ini: () => import("shiki/langs/ini.mjs"),
  csv: () => import("shiki/langs/csv.mjs"),
} as const satisfies Record<string, LanguageLoader>;

type SupportedLanguage = keyof typeof LANGUAGES;

const LANGUAGE_ALIASES: Record<string, SupportedLanguage> = {
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  ts: "typescript",
  mts: "typescript",
  cts: "typescript",
  golang: "go",
  py: "python",
  sh: "bash",
  shell: "bash",
  zsh: "bash",
  yml: "yaml",
  md: "markdown",
  mdx: "markdown",
  htm: "html",
  svg: "xml",
  dockerfile: "docker",
  patch: "diff",
  jsonl: "json",
  ndjson: "json",
  json5: "jsonc",
  conf: "ini",
  cfg: "ini",
  env: "ini",
  properties: "ini",
  tsv: "csv",
};

const BASENAME_LANGUAGES: Record<string, SupportedLanguage> = {
  dockerfile: "docker",
  makefile: "bash",
  ".env": "ini",
  ".gitignore": "ini",
};

let highlighterPromise: Promise<HighlighterCore> | null = null;
const loadedLanguages = new Set<string>();
const pendingLanguageLoads = new Map<string, Promise<void>>();

async function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = Promise.all([
      import("shiki/core"),
      import("shiki/engine/javascript"),
    ])
      .then(([{ createHighlighterCore }, { createJavaScriptRegexEngine }]) =>
        createHighlighterCore({
          themes: [VAZY_SEMANTIC_THEME],
          langs: [],
          engine: createJavaScriptRegexEngine({ forgiving: true }),
        }),
      )
      .catch((error: unknown) => {
        highlighterPromise = null;
        throw error;
      });
  }
  return highlighterPromise;
}

export function canHighlightCode(
  code: string,
  language?: string | null,
): boolean {
  if (!code || !normalizeHighlightLanguage(language)) return false;
  if (code.length > MAX_HIGHLIGHT_CHARS) return false;
  let lineCount = 1;
  for (let i = 0; i < code.length; i += 1) {
    if (code.charCodeAt(i) === 10) {
      lineCount += 1;
      if (lineCount > MAX_HIGHLIGHT_LINES) return false;
    }
  }
  return true;
}

export function normalizeHighlightLanguage(
  language?: string | null,
): SupportedLanguage | null {
  if (!language) return null;
  const cleaned = language.trim().toLowerCase();
  if (!cleaned) return null;
  if (cleaned in LANGUAGES) {
    return cleaned as SupportedLanguage;
  }
  return LANGUAGE_ALIASES[cleaned] ?? null;
}

export function resolveHighlightLanguage(
  language?: string | null,
  fileName?: string | null,
): SupportedLanguage | null {
  const direct = normalizeHighlightLanguage(language);
  if (direct) return direct;
  if (!fileName) return null;
  const base = fileName.split(/[\\/]/).pop()?.trim().toLowerCase() ?? "";
  if (!base) return null;
  const fromBase = BASENAME_LANGUAGES[base];
  if (fromBase) return fromBase;
  const dotIdx = base.lastIndexOf(".");
  if (dotIdx <= 0 || dotIdx === base.length - 1) return null;
  return normalizeHighlightLanguage(base.slice(dotIdx + 1));
}

export function tokenRoleToClassName(role?: string): string | undefined {
  if (!role) return undefined;
  return TOKEN_ROLE_CLASS[role as SyntaxTokenRole];
}

export interface LoadedHighlighter {
  highlight: (
    code: string,
    state?: GrammarState,
  ) => {
    lines: React.ReactNode[];
    state: GrammarState | undefined;
  };
}

export async function loadHighlighter(language: string): Promise<LoadedHighlighter | null> {
  const lang = normalizeHighlightLanguage(language);
  if (!lang) {
    return null;
  }

  const shiki = await getHighlighter();

  if (!loadedLanguages.has(lang)) {
    let pending = pendingLanguageLoads.get(lang);
    if (!pending) {
      pending = LANGUAGES[lang]()
        .then((mod) => shiki.loadLanguage(mod.default))
        .then(() => {
          loadedLanguages.add(lang);
        })
        .finally(() => {
          pendingLanguageLoads.delete(lang);
        });
      pendingLanguageLoads.set(lang, pending);
    }
    await pending;
  }

  return {
    highlight(code: string, state?: GrammarState) {
      const lfCode = code.replace(/\r\n?/g, "\n");
      const normalized = lfCode.endsWith("\n") ? lfCode.slice(0, -1) : lfCode;
      const result = shiki.codeToTokens(normalized, {
        lang,
        theme: "vazy-semantic",
        ...(state ? { grammarState: state } : {}),
      });

      return {
        lines: result.tokens.map<React.ReactNode>((line) =>
          line.map((token, index) => {
            const cls = tokenRoleToClassName(token.color);
            return React.createElement(
              "span",
              cls ? { key: index, className: cls } : { key: index },
              token.content,
            );
          }),
        ),
        state: shiki.getLastGrammarState(result.tokens),
      };
    },
  };
}

export async function highlightCode(
  code: string,
  language?: string | null,
): Promise<React.ReactNode[] | null> {
  const normalizedLang = normalizeHighlightLanguage(language);
  if (!normalizedLang || !canHighlightCode(code, normalizedLang)) return null;

  const highlighter = await loadHighlighter(normalizedLang);
  if (!highlighter) return null;

  return highlighter.highlight(code).lines;
}
