export type ZaloTextStyleName =
  | "bold"
  | "italic"
  | "underline"
  | "strike"
  | "red"
  | "orange"
  | "yellow"
  | "green"
  | "blue"
  | "violet"
  | "pink"
  | "gray"
  | "big"
  | "small"
  | "unordered_list"
  | "ordered_list"
  | "indent";

export interface TextStyleRange {
  start: number;
  len: number;
  st: string;
}

export interface TextStyleToken {
  readonly id: ZaloTextStyleName;
  readonly className: string;
  readonly swatchClass?: string;
}

export const TEXT_STYLE_COLOR_OPTIONS = [
  { id: "red", wireCode: "c_db342e", textClass: "text-destructive-text", swatchClass: "bg-destructive" },
  { id: "orange", wireCode: "c_f27806", textClass: "text-chart-3", swatchClass: "bg-chart-3" },
  { id: "yellow", wireCode: "c_f7b503", textClass: "text-chart-3", swatchClass: "bg-chart-3" },
  { id: "green", wireCode: "c_15a85f", textClass: "text-status-live", swatchClass: "bg-status-live" },
  { id: "blue", wireCode: "c_0068ff", textClass: "text-brand", swatchClass: "bg-brand" },
  { id: "violet", wireCode: "c_7b5cf5", textClass: "text-chart-4", swatchClass: "bg-chart-4" },
  { id: "pink", wireCode: "c_e84c88", textClass: "text-chart-5", swatchClass: "bg-chart-5" },
  { id: "gray", wireCode: "c_7589a3", textClass: "text-muted-foreground", swatchClass: "bg-muted-foreground" },
] as const;

const WIRE_TO_TEXT_STYLE_CLASS: Record<string, string> = {
  b: "font-semibold",
  bold: "font-semibold",
  i: "italic",
  italic: "italic",
  u: "underline underline-offset-2",
  underline: "underline underline-offset-2",
  s: "line-through",
  strike: "line-through",
  f_18: "text-base font-medium",
  big: "text-base font-medium",
  f_13: "text-xs",
  small: "text-xs",
  c_db342e: "text-destructive-text",
  c_f27806: "text-chart-3",
  c_f7b503: "text-chart-3",
  c_15a85f: "text-status-live",
  c_0068ff: "text-brand",
  c_3989ff: "text-brand",
  c_7b5cf5: "text-chart-4",
  c_e84c88: "text-chart-5",
  c_7589a3: "text-muted-foreground",
  red: "text-destructive-text",
  orange: "text-chart-3",
  yellow: "text-chart-3",
  green: "text-status-live",
  blue: "text-brand",
  violet: "text-chart-4",
  pink: "text-chart-5",
  gray: "text-muted-foreground",
  lst_1: "ps-2",
  lst_2: "ps-2",
  unordered_list: "ps-2",
  ordered_list: "ps-2",
  ind_1: "ps-4",
  indent: "ps-4",
};

export function resolveTextStyleClass(rawStyle: string): string {
  const tokens = rawStyle
    .split(/[,\s]+/)
    .map((part) => part.trim().toLowerCase())
    .filter(Boolean);

  const classes: string[] = [];
  for (const token of tokens) {
    const mapped = WIRE_TO_TEXT_STYLE_CLASS[token];
    if (mapped) {
      classes.push(mapped);
    } else if (token.startsWith("c_")) {
      classes.push("text-brand");
    }
  }
  return classes.join(" ");
}
