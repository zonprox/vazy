import { normalizeEpochMs } from "../i18n/formatters.ts";

export function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

export function formatLocalDateValue(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`;
}

export function parseLocalDateValue(value: string): Date | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(trimmed);
  if (!match) return undefined;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  if (!Number.isInteger(year) || !Number.isInteger(month) || !Number.isInteger(day)) {
    return undefined;
  }
  const d = new Date(year, month - 1, day);
  if (d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day) {
    return undefined;
  }
  return d;
}

export function parseLocalDateTimeValue(value: string): { date: Date; time: string } | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const match = /^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})/.exec(trimmed);
  if (!match) return undefined;
  const datePart = match[1];
  const timePart = match[2];
  if (!datePart || !timePart) return undefined;
  const date = parseLocalDateValue(datePart);
  if (!date) return undefined;
  const [hhStr, mmStr] = timePart.split(":");
  const hh = Number(hhStr);
  const mm = Number(mmStr);
  if (
    !Number.isInteger(hh) ||
    !Number.isInteger(mm) ||
    hh < 0 ||
    hh > 23 ||
    mm < 0 ||
    mm > 59
  ) {
    return undefined;
  }
  date.setHours(hh, mm, 0, 0);
  return { date, time: `${pad2(hh)}:${pad2(mm)}` };
}

export function epochToLocalDateTimeInput(epoch: number): string {
  const ms = normalizeEpochMs(epoch);
  if (ms === 0) return "";
  const d = new Date(ms);
  return `${formatLocalDateValue(d)}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

export function localDateTimeInputToEpochSec(value: string): number {
  const parsed = parseLocalDateTimeValue(value);
  if (!parsed) return 0;
  return Math.floor(parsed.date.getTime() / 1000);
}
