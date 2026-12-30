import type { Locale } from "@/lib/api";

function toLocaleTag(locale: Locale): string {
  return locale === "vi" ? "vi-VN" : "en-US";
}

export function normalizeEpochMs(unixSecondsOrMs: number): number {
  if (!Number.isFinite(unixSecondsOrMs) || unixSecondsOrMs <= 0) {
    return 0;
  }
  return unixSecondsOrMs < 1_000_000_000_000 ? unixSecondsOrMs * 1000 : unixSecondsOrMs;
}

const dateTimeFormatCache = new Map<string, Intl.DateTimeFormat>();
const numberFormatCache = new Map<string, Intl.NumberFormat>();
const relativeTimeFormatCache = new Map<Locale, Intl.RelativeTimeFormat>();
const pluralRulesCache = new Map<Locale, Intl.PluralRules>();

interface DurationInput {
  days?: number;
  hours?: number;
  minutes?: number;
  seconds?: number;
}

interface DurationFormatterLike {
  format(duration: DurationInput): string;
}

type DurationFormatCtor = new (
  locales: string,
  options: { style: "narrow" | "short" | "long"; secondsDisplay?: "auto" | "always" },
) => DurationFormatterLike;

const durationFormatCache = new Map<string, DurationFormatterLike | null>();

function getDurationFormatter(
  locale: Locale,
  style: "narrow" | "short" | "long" = "narrow",
  alwaysShowSeconds = false,
): DurationFormatterLike | null {
  const cacheKey = `${locale}:${style}:${alwaysShowSeconds ? "s1" : "s0"}`;
  const cached = durationFormatCache.get(cacheKey);
  if (cached !== undefined) {
    return cached;
  }
  const ctor =
    "DurationFormat" in Intl && typeof (Intl as { DurationFormat?: unknown }).DurationFormat === "function"
      ? ((Intl as { DurationFormat: DurationFormatCtor }).DurationFormat)
      : null;
  const fmt = ctor
    ? new ctor(
        toLocaleTag(locale),
        alwaysShowSeconds ? { style, secondsDisplay: "always" } : { style },
      )
    : null;
  durationFormatCache.set(cacheKey, fmt);
  return fmt;
}

export function selectPluralCategory(count: number, locale: Locale): Intl.LDMLPluralRule {
  let rules = pluralRulesCache.get(locale);
  if (!rules) {
    rules = new Intl.PluralRules(toLocaleTag(locale));
    pluralRulesCache.set(locale, rules);
  }
  return rules.select(count);
}

function getDateTimeFormatter(
  locale: Locale,
  key: string,
  options: Intl.DateTimeFormatOptions,
): Intl.DateTimeFormat {
  const cacheKey = `${locale}:${key}`;
  let fmt = dateTimeFormatCache.get(cacheKey);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(toLocaleTag(locale), options);
    dateTimeFormatCache.set(cacheKey, fmt);
  }
  return fmt;
}

function getNumberFormatter(
  locale: Locale,
  key: string,
  options?: Intl.NumberFormatOptions,
): Intl.NumberFormat {
  const cacheKey = `${locale}:${key}`;
  let fmt = numberFormatCache.get(cacheKey);
  if (!fmt) {
    fmt = new Intl.NumberFormat(toLocaleTag(locale), options);
    numberFormatCache.set(cacheKey, fmt);
  }
  return fmt;
}

function getRelativeTimeFormatter(locale: Locale): Intl.RelativeTimeFormat {
  let fmt = relativeTimeFormatCache.get(locale);
  if (!fmt) {
    fmt = new Intl.RelativeTimeFormat(toLocaleTag(locale), { numeric: "auto" });
    relativeTimeFormatCache.set(locale, fmt);
  }
  return fmt;
}

export function toIsoDateTime(unixSecondsOrMs: number): string | undefined {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  return ms > 0 ? new Date(ms).toISOString() : undefined;
}

export function formatDate(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  return getDateTimeFormatter(locale, "d-med", {
    dateStyle: "medium",
  }).format(ms);
}

export function formatDateTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  return getDateTimeFormatter(locale, "dt-med-short", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(ms);
}

export function formatShortTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  return getDateTimeFormatter(locale, "t-2d", {
    hour: "2-digit",
    minute: "2-digit",
  }).format(ms);
}

export function getLocalDayKey(unixSecondsOrMs: number): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "unknown";
  const d = new Date(ms);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

export function formatDayDivider(
  unixSecondsOrMs: number,
  locale: Locale,
  labels: { today: string; yesterday: string },
): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return labels.today;
  const now = new Date();
  const todayKey = getLocalDayKey(now.getTime());
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  const yesterdayKey = getLocalDayKey(yesterday.getTime());
  const key = getLocalDayKey(ms);

  if (key === todayKey) return labels.today;
  if (key === yesterdayKey) return labels.yesterday;
  return getDateTimeFormatter(locale, "d-med", { dateStyle: "medium" }).format(ms);
}

export function formatNumber(value: number, locale: Locale): string {
  return getNumberFormatter(locale, "num").format(value);
}

export function formatPercent(ratio: number, locale: Locale): string {
  return getNumberFormatter(locale, "pct", {
    style: "percent",
    maximumFractionDigits: 0,
  }).format(ratio);
}

export function formatRelativeTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  const diffSec = Math.round((ms - Date.now()) / 1000);
  const absSec = Math.abs(diffSec);
  const rtf = getRelativeTimeFormatter(locale);

  if (absSec < 60) return rtf.format(diffSec, "second");
  const diffMin = Math.round(diffSec / 60);
  if (Math.abs(diffMin) < 60) return rtf.format(diffMin, "minute");
  const diffHr = Math.round(diffMin / 60);
  if (Math.abs(diffHr) < 24) return rtf.format(diffHr, "hour");
  const diffDay = Math.round(diffHr / 24);
  if (Math.abs(diffDay) < 7) return rtf.format(diffDay, "day");
  const diffWeek = Math.round(diffDay / 7);
  if (Math.abs(diffWeek) < 5) return rtf.format(diffWeek, "week");
  const diffMonth = Math.round(diffDay / 30);
  if (Math.abs(diffMonth) < 12) return rtf.format(diffMonth, "month");
  const diffYear = Math.round(diffDay / 365);
  return rtf.format(diffYear, "year");
}

export function formatMediaDuration(durationMs: number, locale: Locale): string {
  const totalSec = Math.max(0, Math.round(durationMs / 1000));
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return `${formatNumber(mins, locale)}:${getNumberFormatter(locale, "2d", { minimumIntegerDigits: 2 }).format(secs)}`;
}

export function formatDuration(seconds: number, locale: Locale): string {
  const safe = Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : 0;
  const days = Math.floor(safe / 86_400);
  const hours = Math.floor((safe % 86_400) / 3_600);
  const minutes = Math.floor((safe % 3_600) / 60);
  const secs = safe % 60;

  const showSecondsOnly = days === 0 && hours === 0 && minutes === 0;
  const fmt = getDurationFormatter(locale, "narrow", showSecondsOnly);
  if (fmt) {
    const dur: DurationInput = {};
    if (days > 0) dur.days = days;
    if (hours > 0) dur.hours = hours;
    if (minutes > 0) dur.minutes = minutes;
    if (showSecondsOnly) dur.seconds = secs;
    const formatted = fmt.format(dur);
    if (formatted) return formatted;
  }

  if (days > 0) return `${formatNumber(days, locale)}d ${formatNumber(hours, locale)}h`;
  if (hours > 0) return `${formatNumber(hours, locale)}h ${formatNumber(minutes, locale)}m`;
  if (minutes > 0) return `${formatNumber(minutes, locale)}m`;
  return `${formatNumber(secs, locale)}s`;
}

export function formatFileSize(bytes: number, locale: Locale): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"] as const;
  let value = bytes;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  const nf = getNumberFormatter(locale, unitIdx === 0 ? "f0" : "f1", {
    maximumFractionDigits: unitIdx === 0 ? 0 : 1,
  });
  return `${nf.format(value)} ${units[unitIdx]}`;
}
