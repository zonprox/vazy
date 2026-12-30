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

export const TEXT_STYLE_COLOR_OPTIONS = [
  { id: "red", wireCode: "c_db342e", textClass: "text-destructive-text", swatchClass: "bg-destructive" },
  { id: "orange", wireCode: "c_f27806", textClass: "text-warning-text", swatchClass: "bg-chart-3" },
  { id: "yellow", wireCode: "c_f7b503", textClass: "text-warning-text underline decoration-chart-3 decoration-2 underline-offset-2", swatchClass: "bg-chart-3/70 ring-1 ring-inset ring-chart-3" },
  { id: "green", wireCode: "c_15a85f", textClass: "text-status-live-text", swatchClass: "bg-status-live" },
  { id: "blue", wireCode: "c_0068ff", textClass: "text-brand-text", swatchClass: "bg-brand" },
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
  lst_1: "ps-2",
  lst_2: "ps-2",
  unordered_list: "ps-2",
  ordered_list: "ps-2",
  ind_1: "ps-4",
  indent: "ps-4",
};

const WIRE_TO_INCOMING_COLOR_CLASS: Record<string, string> = {
  c_db342e: "text-destructive-text",
  c_f27806: "text-warning-text",
  c_f7b503: "text-warning-text underline decoration-chart-3 decoration-2 underline-offset-2",
  c_15a85f: "text-status-live-text",
  c_0068ff: "text-brand-text",
  c_3989ff: "text-brand-text",
  c_7b5cf5: "text-chart-4",
  c_e84c88: "text-chart-5",
  c_7589a3: "text-muted-foreground",
  red: "text-destructive-text",
  orange: "text-warning-text",
  yellow: "text-warning-text underline decoration-chart-3 decoration-2 underline-offset-2",
  green: "text-status-live-text",
  blue: "text-brand-text",
  violet: "text-chart-4",
  pink: "text-chart-5",
  gray: "text-muted-foreground",
};

/**
 * On self-sent bubbles (`bg-primary text-primary-foreground`), colored foreground
 * text cannot achieve WCAG 2.2 AA 4.5:1 against inverted primary surfaces in both
 * light and dark themes. Keep `text-primary-foreground` and render a semantic
 * colored underline accent instead.
 */
const WIRE_TO_SELF_COLOR_CLASS: Record<string, string> = {
  c_db342e: "underline decoration-destructive decoration-2 underline-offset-2",
  c_f27806: "underline decoration-chart-3 decoration-2 underline-offset-2",
  c_f7b503: "underline decoration-chart-3 decoration-wavy underline-offset-2",
  c_15a85f: "underline decoration-status-live decoration-2 underline-offset-2",
  c_0068ff: "underline decoration-brand decoration-2 underline-offset-2",
  c_3989ff: "underline decoration-brand decoration-2 underline-offset-2",
  c_7b5cf5: "underline decoration-chart-4 decoration-2 underline-offset-2",
  c_e84c88: "underline decoration-chart-5 decoration-2 underline-offset-2",
  c_7589a3: "opacity-85",
  red: "underline decoration-destructive decoration-2 underline-offset-2",
  orange: "underline decoration-chart-3 decoration-2 underline-offset-2",
  yellow: "underline decoration-chart-3 decoration-wavy underline-offset-2",
  green: "underline decoration-status-live decoration-2 underline-offset-2",
  blue: "underline decoration-brand decoration-2 underline-offset-2",
  violet: "underline decoration-chart-4 decoration-2 underline-offset-2",
  pink: "underline decoration-chart-5 decoration-2 underline-offset-2",
  gray: "opacity-85",
};

export function resolveTextStyleClass(rawStyle: string, isSelf = false): string {
  const tokens = rawStyle
    .split(/[,\s]+/)
    .map((part) => part.trim().toLowerCase())
    .filter(Boolean);

  const colorMap = isSelf ? WIRE_TO_SELF_COLOR_CLASS : WIRE_TO_INCOMING_COLOR_CLASS;
  const classes: string[] = [];
  for (const token of tokens) {
    const structural = WIRE_TO_TEXT_STYLE_CLASS[token];
    if (structural) {
      classes.push(structural);
      continue;
    }
    const color = colorMap[token];
    if (color) {
      classes.push(color);
    } else if (token.startsWith("c_")) {
      classes.push(
        isSelf
          ? "underline decoration-brand decoration-2 underline-offset-2"
          : "text-brand-text",
      );
    }
  }
  return classes.join(" ");
}
