import * as React from "react";
import { cn } from "cn";
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxInput,
} from "@/components/ui/combobox";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useOptionalI18n } from "@/i18n/context";
import { normalizeSearchText } from "@/lib/search-normalize";

export interface SearchableComboboxOption {
  value: string;
  label: string;
  description?: string;
  keywords?: string;
}

export interface SearchableComboboxProps {
  id?: string;
  inputRef?: React.Ref<HTMLInputElement>;
  items: readonly SearchableComboboxOption[];
  value: string | null;
  onValueChange: (value: string | null) => void;
  placeholder?: string;
  emptyLabel?: string;
  disabled?: boolean;
  invalid?: boolean;
  describedBy?: string | undefined;
  ariaLabel?: string;
  showClear?: boolean;
  className?: string;
  align?: "start" | "center" | "end";
}

export function SearchableCombobox({
  id,
  inputRef,
  items,
  value,
  onValueChange,
  placeholder,
  emptyLabel,
  disabled = false,
  invalid = false,
  describedBy,
  ariaLabel,
  showClear = true,
  className,
  align = "start",
}: SearchableComboboxProps) {
  const { t } = useOptionalI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const effectiveItems = React.useMemo(() => {
    if (!value) return items;
    if (items.some((item) => item.value === value)) return items;
    return [{ value, label: value }, ...items];
  }, [items, value]);

  const selectedItem = React.useMemo(
    () => (value ? (effectiveItems.find((item) => item.value === value) ?? null) : null),
    [effectiveItems, value],
  );

  const filterItem = React.useCallback(
    (item: SearchableComboboxOption, query: string): boolean => {
      const q = normalizeSearchText(query);
      if (!q) return true;
      const haystack = normalizeSearchText(
        `${item.label} ${item.value} ${item.description ?? ""} ${item.keywords ?? ""}`,
      );
      return haystack.includes(q);
    },
    [],
  );

  return (
    <Combobox<SearchableComboboxOption>
      items={effectiveItems}
      value={selectedItem}
      disabled={disabled}
      itemToStringLabel={(item) => item.label}
      itemToStringValue={(item) => item.value}
      isItemEqualToValue={(a, b) => a.value === b.value}
      filter={filterItem}
      onValueChange={(next) => onValueChange(next ? next.value : null)}
    >
      <ComboboxInput
        id={id}
        ref={inputRef}
        disabled={disabled}
        showTrigger
        showClear={showClear && Boolean(selectedItem)}
        placeholder={placeholder ?? t.common.selectOptionPlaceholder}
        aria-label={ariaLabel}
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy}
        onCompositionEnd={onCompositionEnd}
        onKeyDown={(e) => {
          if (e.key === "Enter" && isImeComposing(e)) {
            e.preventDefault();
          }
        }}
        className={cn("w-full", className)}
      />
      <ComboboxContent align={align}>
        <ComboboxEmpty>{emptyLabel ?? t.nav.commandPaletteEmpty}</ComboboxEmpty>
        <ComboboxList>
          {(item: SearchableComboboxOption) => (
            <ComboboxItem key={item.value} value={item}>
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="truncate">{item.label}</span>
                {item.description ? (
                  <span className="truncate font-mono text-xs text-muted-foreground">
                    {item.description}
                  </span>
                ) : null}
              </div>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
