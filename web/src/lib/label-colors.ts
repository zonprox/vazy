export interface LabelColorToken {
  readonly id: string;
  readonly wireHex: string;
  readonly badgeClass: string;
  readonly dotClass: string;
  readonly ringClass: string;
}

export const LABEL_COLOR_PALETTE: readonly LabelColorToken[] = [
  {
    id: "blue",
    wireHex: "0068ff",
    badgeClass: "border-brand/35 bg-brand/12 text-foreground",
    dotClass: "bg-brand",
    ringClass: "ring-brand/40",
  },
  {
    id: "teal",
    wireHex: "00a8a8",
    badgeClass: "border-chart-2/35 bg-chart-2/12 text-foreground",
    dotClass: "bg-chart-2",
    ringClass: "ring-chart-2/40",
  },
  {
    id: "amber",
    wireHex: "f27806",
    badgeClass: "border-chart-3/35 bg-chart-3/12 text-foreground",
    dotClass: "bg-chart-3",
    ringClass: "ring-chart-3/40",
  },
  {
    id: "violet",
    wireHex: "7b5cf5",
    badgeClass: "border-chart-4/35 bg-chart-4/12 text-foreground",
    dotClass: "bg-chart-4",
    ringClass: "ring-chart-4/40",
  },
  {
    id: "rose",
    wireHex: "e84c88",
    badgeClass: "border-chart-5/35 bg-chart-5/12 text-foreground",
    dotClass: "bg-chart-5",
    ringClass: "ring-chart-5/40",
  },
  {
    id: "green",
    wireHex: "15a85f",
    badgeClass: "border-status-live/35 bg-status-live/12 text-foreground",
    dotClass: "bg-status-live",
    ringClass: "ring-status-live/40",
  },
  {
    id: "red",
    wireHex: "db342e",
    badgeClass: "border-destructive/35 bg-destructive/12 text-foreground",
    dotClass: "bg-destructive",
    ringClass: "ring-destructive/40",
  },
  {
    id: "neutral",
    wireHex: "7589a3",
    badgeClass: "border-border bg-muted text-foreground",
    dotClass: "bg-muted-foreground",
    ringClass: "ring-ring/40",
  },
] as const;

const HEX_DIGIT_TO_TOKEN_INDEX: Record<string, number> = {
  "0068ff": 0,
  "2489ff": 0,
  "3b82f6": 0,
  "00a8a8": 1,
  "14b8a6": 1,
  "009688": 1,
  "f27806": 2,
  "f7b503": 2,
  "f59e0b": 2,
  "ff9800": 2,
  "7b5cf5": 3,
  "8b5cf6": 3,
  "9c27b0": 3,
  "e84c88": 4,
  "ec4899": 4,
  "e91e63": 4,
  "15a85f": 5,
  "22c55e": 5,
  "4caf50": 5,
  "db342e": 6,
  "ef4444": 6,
  "e53935": 6,
  "7589a3": 7,
  "6b7280": 7,
};

function hashCode(value: string): number {
  let h = 0;
  for (let i = 0; i < value.length; i += 1) {
    h = (h * 31 + value.charCodeAt(i)) | 0;
  }
  return Math.abs(h);
}

export function resolveLabelColorToken(rawColor: string | undefined | null): LabelColorToken {
  const normalized = (rawColor ?? "").trim().replace(/^#/, "").toLowerCase();
  if (!normalized) {
    return LABEL_COLOR_PALETTE[0]!;
  }

  const byName = LABEL_COLOR_PALETTE.find((item) => item.id === normalized);
  if (byName) {
    return byName;
  }

  const mappedIndex = HEX_DIGIT_TO_TOKEN_INDEX[normalized];
  if (mappedIndex !== undefined) {
    return LABEL_COLOR_PALETTE[mappedIndex] ?? LABEL_COLOR_PALETTE[0]!;
  }

  const fallbackIndex = hashCode(normalized) % LABEL_COLOR_PALETTE.length;
  return LABEL_COLOR_PALETTE[fallbackIndex] ?? LABEL_COLOR_PALETTE[0]!;
}

export function getLabelBadgeClass(rawColor: string | undefined | null): string {
  return resolveLabelColorToken(rawColor).badgeClass;
}

export function getLabelDotClass(rawColor: string | undefined | null): string {
  return resolveLabelColorToken(rawColor).dotClass;
}

export function getLabelWireHex(rawColor: string | undefined | null): string {
  return `#${resolveLabelColorToken(rawColor).wireHex}`;
}
