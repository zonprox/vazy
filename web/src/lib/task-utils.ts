import type { ComponentProps } from "react";

import type { Progress } from "@/components/ui/progress";

export function chunkIds(ids: readonly string[], size: number): string[][] {
  const step = Math.max(1, Math.floor(size));
  const chunks: string[][] = [];
  for (let i = 0; i < ids.length; i += step) {
    chunks.push(ids.slice(i, i + step));
  }
  return chunks;
}

export function clampProgress(value: number): number {
  return Number.isFinite(value) ? Math.min(100, Math.max(0, value)) : 0;
}

export function taskProgressVariant(
  status: string,
  progressPct: number,
): ComponentProps<typeof Progress>["variant"] {
  if (status === "overdue") return "destructive";
  if (progressPct >= 100) return "success";
  return "brand";
}

export function usageProgressVariant(
  usagePct: number,
  thresholds?: { warningAt?: number; destructiveAt?: number },
): ComponentProps<typeof Progress>["variant"] {
  const warningAt = thresholds?.warningAt ?? 70;
  const destructiveAt = thresholds?.destructiveAt ?? 90;
  if (usagePct >= destructiveAt) return "destructive";
  if (usagePct >= warningAt) return "warning";
  return "brand";
}
