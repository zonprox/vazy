import type { Locale } from "@/lib/api";

interface TemporalModule {
  Temporal: typeof globalThis.Temporal;
}

let temporalReadyPromise: Promise<void> | undefined;

export function ensureTemporal(): Promise<void> {
  if (typeof globalThis.Temporal !== "undefined") {
    return Promise.resolve();
  }
  temporalReadyPromise ??= import("temporal-polyfill").then((mod: unknown) => {
    const typed = mod as TemporalModule;
    if (typeof globalThis.Temporal === "undefined" && typed.Temporal) {
      (globalThis as { Temporal: typeof globalThis.Temporal }).Temporal = typed.Temporal;
    }
  });
  return temporalReadyPromise;
}

function toLocaleTag(locale: Locale): string {
  return locale === "vi" ? "vi-VN" : "en-US";
}

function normalizeEpochMs(unixSecondsOrMs: number): number {
  if (!Number.isFinite(unixSecondsOrMs) || unixSecondsOrMs <= 0) {
    return 0;
  }
  return unixSecondsOrMs < 1_000_000_000_000 ? unixSecondsOrMs * 1000 : unixSecondsOrMs;
}

export function formatDateTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  return new Intl.DateTimeFormat(toLocaleTag(locale), {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(ms);
}

export function formatShortTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  return new Intl.DateTimeFormat(toLocaleTag(locale), {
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
  return new Intl.DateTimeFormat(toLocaleTag(locale), { dateStyle: "medium" }).format(ms);
}

export function formatNumber(value: number, locale: Locale): string {
  return new Intl.NumberFormat(toLocaleTag(locale)).format(value);
}

export function formatPercent(ratio: number, locale: Locale): string {
  return new Intl.NumberFormat(toLocaleTag(locale), {
    style: "percent",
    maximumFractionDigits: 0,
  }).format(ratio);
}

export function formatRelativeTime(unixSecondsOrMs: number, locale: Locale): string {
  const ms = normalizeEpochMs(unixSecondsOrMs);
  if (ms === 0) return "—";
  const diffSec = Math.round((ms - Date.now()) / 1000);
  const absSec = Math.abs(diffSec);
  const rtf = new Intl.RelativeTimeFormat(toLocaleTag(locale), { numeric: "auto" });

  if (absSec < 60) return rtf.format(diffSec, "second");
  const diffMin = Math.round(diffSec / 60);
  if (Math.abs(diffMin) < 60) return rtf.format(diffMin, "minute");
  const diffHr = Math.round(diffMin / 60);
  if (Math.abs(diffHr) < 24) return rtf.format(diffHr, "hour");
  const diffDay = Math.round(diffHr / 24);
  return rtf.format(diffDay, "day");
}

export function formatDurationMinutes(minutes: number, locale: Locale): string {
  const safeMinutes = Math.max(0, Math.round(minutes));
  const hours = Math.floor(safeMinutes / 60);
  const mins = safeMinutes % 60;
  const tag = toLocaleTag(locale);

  const DurationFormatCtor = (
    Intl as unknown as {
      DurationFormat?: new (
        loc: string,
        opts: { style: "short" | "long" | "narrow" },
      ) => { format: (d: { hours?: number; minutes?: number }) => string };
    }
  ).DurationFormat;

  if (DurationFormatCtor) {
    return new DurationFormatCtor(tag, { style: "short" }).format({
      ...(hours > 0 ? { hours } : {}),
      minutes: mins,
    });
  }
  return hours > 0 ? `${hours}h ${mins}m` : `${mins}m`;
}
