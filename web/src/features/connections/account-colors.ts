export const ACCOUNT_COLOR_SWATCHES = [
  { value: "blue", dotClass: "bg-chart-1" },
  { value: "teal", dotClass: "bg-chart-2" },
  { value: "amber", dotClass: "bg-chart-3" },
  { value: "violet", dotClass: "bg-chart-4" },
] as const;

export type AccountColorTag = (typeof ACCOUNT_COLOR_SWATCHES)[number]["value"];

export function getAccountColorDotClass(colorTag: string): string {
  const found = ACCOUNT_COLOR_SWATCHES.find((s) => s.value === colorTag);
  return found ? found.dotClass : ACCOUNT_COLOR_SWATCHES[0].dotClass;
}
